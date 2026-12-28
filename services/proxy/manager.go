package proxy

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/shell"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/compose-spec/compose-go/template"
	"github.com/gofrs/flock"
)

const (
	caddyContainer = "kool-proxy"
	caddyImage     = "caddy:2.10-alpine"
	caddyVolume    = "kool_proxy"
	caddyAdminURL  = "http://127.0.0.1:2019"
	caddyAdminHost = "kool-proxy-admin"
	caddyAdminNet  = "kool_proxy_admin"
	caddyStartCmd  = "exec caddy run --config /etc/kool-proxy/caddy.json"
	defaultNetwork = "kool_global"
)

// Manager controls Kool's local proxy routes.
type Manager interface {
	Prepare([]string) (func(bool) error, error)
	Remove([]string) error
	RemoveProject(string, []string) error
	Trust() error
	Aliases() ([]Alias, error)
}

// Alias describes a configured proxy service's internal Docker DNS name.
type Alias struct {
	Project string
	Service string
	Network string
	Name    string
}

type route struct {
	Service string
	Listen  int
	Target  int
	Hosts   []string
	HTTPS   bool
}

type config struct {
	Domain  string
	HTTPS   bool
	Network string
	Routes  []route
}

// DefaultManager manages a global Caddy container through its Admin API.
type DefaultManager struct {
	shell           shell.Shell
	env             environment.EnvStorage
	http            *http.Client
	adminURL        string
	projectOverride string
	generation      string
}

var prepareGeneration atomic.Uint64

// NewManager creates a proxy manager for the current project.
func NewManager(sh shell.Shell, env environment.EnvStorage) Manager {
	return &DefaultManager{shell: sh, env: env, http: &http.Client{Timeout: 2 * time.Second}, adminURL: caddyAdminURL}
}

// Prepare ensures Caddy is running, applies network aliases, and registers routes.
func (m *DefaultManager) Prepare(services []string) (finish func(bool) error, err error) {
	finish = func(bool) error { return nil }
	var cfg *config
	if cfg, err = m.loadConfig(); err != nil || cfg == nil {
		return
	}
	m.generation = fmt.Sprintf("%d-%d", os.Getpid(), prepareGeneration.Add(1))

	requested := make(map[string]bool, len(services))
	for _, service := range services {
		requested[service] = true
	}
	var routes []route
	for _, route := range cfg.Routes {
		if len(requested) == 0 || requested[route.Service] {
			routes = append(routes, route)
		}
	}
	previousComposeFiles := m.env.Get("COMPOSE_FILE")
	var override string
	if len(routes) > 0 {
		if override, err = m.createAliasOverride(cfg.Network, routes); err != nil {
			return
		}
	}
	cleanupOverride := func() {
		m.env.Set("COMPOSE_FILE", previousComposeFiles)
		if override != "" {
			_ = os.Remove(override)
		}
	}

	var unlock func()
	if unlock, err = m.acquireConfigLock(); err != nil {
		cleanupOverride()
		return func(bool) error { return nil }, err
	}
	lockHeld := true
	defer func() {
		if lockHeld {
			unlock()
		}
	}()

	if len(routes) == 0 {
		running, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{.State.Running}}", caddyContainer))
		if inspectErr != nil {
			unlock()
			lockHeld = false
			cleanupOverride()
			return func(bool) error { return nil }, nil
		}
		if running != "true" {
			if err = m.shell.Interactive(builder.NewCommand("docker", "start"), caddyContainer); err != nil {
				cleanupOverride()
				return func(bool) error { return nil }, err
			}
		}
		if err = m.waitForCaddy(); err != nil {
			cleanupOverride()
			return func(bool) error { return nil }, err
		}
	} else if err = m.ensureCaddy(cfg.Network, cfg.Routes); err != nil {
		cleanupOverride()
		return func(bool) error { return nil }, err
	}

	var snapshot []byte
	var snapshotExists bool
	if snapshot, snapshotExists, err = m.snapshotApps(); err != nil {
		cleanupOverride()
		return func(bool) error { return nil }, err
	}
	rollback := func() error { return m.restoreApps(snapshot, snapshotExists) }
	if err = m.registerTLSUnlocked(cfg.Routes); err != nil {
		err = errors.Join(err, rollback())
		cleanupOverride()
		return func(bool) error { return nil }, err
	}
	for _, route := range routes {
		if _, err = m.registerUnlocked(route); err != nil {
			err = errors.Join(err, rollback())
			cleanupOverride()
			return func(bool) error { return nil }, err
		}
	}
	if err = m.reconcileRoutesUnlocked(cfg.Routes); err != nil {
		err = errors.Join(err, rollback())
		cleanupOverride()
		return func(bool) error { return nil }, err
	}
	committed, committedExists, snapshotErr := m.snapshotApps()
	if snapshotErr != nil {
		snapshotErr = errors.Join(snapshotErr, rollback())
		cleanupOverride()
		return func(bool) error { return nil }, snapshotErr
	}
	unlock()
	lockHeld = false
	finished := false
	finish = func(success bool) error {
		if finished {
			return nil
		}
		finished = true
		cleanupOverride()
		if success {
			return m.withConfigLock(func() error {
				finalSnapshot, finalExists, snapshotErr := m.snapshotApps()
				if snapshotErr != nil {
					return snapshotErr
				}
				apply := func() error {
					if err := m.registerTLSUnlocked(cfg.Routes); err != nil {
						return err
					}
					for _, route := range routes {
						if _, err := m.registerUnlocked(route); err != nil {
							return err
						}
					}
					if err := m.reconcileRoutesUnlocked(cfg.Routes); err != nil {
						return err
					}
					return m.persistApps()
				}
				if applyErr := apply(); applyErr != nil {
					return errors.Join(applyErr, m.restoreApps(finalSnapshot, finalExists))
				}
				return nil
			})
		}
		return m.withConfigLock(func() error {
			if err := m.rollbackGeneration(committed, committedExists, snapshot, snapshotExists); err != nil {
				return err
			}
			return m.persistApps()
		})
	}
	return
}

// Remove deletes all proxy routes belonging to the current project.
func (m *DefaultManager) Remove(services []string) error {
	_, err := m.loadConfig()
	if err != nil {
		return err
	}
	if _, err = m.shell.Exec(builder.NewCommand("docker", "inspect", caddyContainer)); err != nil {
		return nil
	}
	return m.withConfigLock(func() error {
		if err = m.removeProjectRoutesUnlocked(services); err != nil {
			return err
		}
		if len(services) == 0 {
			if err = m.deleteRoute(m.tlsID()); err != nil {
				return err
			}
		}
		if err := m.persistApps(); err != nil {
			return err
		}
		return m.stopIfUnusedUnlocked()
	})
}

// RemoveProject removes proxy routes for an explicit Compose project.
func (m *DefaultManager) RemoveProject(project string, services []string) error {
	manager := *m
	manager.projectOverride = project
	if _, err := manager.shell.Exec(builder.NewCommand("docker", "inspect", caddyContainer)); err != nil {
		return nil
	}
	return manager.withConfigLock(func() error {
		if err := manager.removeProjectRoutesUnlocked(services); err != nil {
			return err
		}
		if len(services) == 0 {
			if err := manager.deleteRoute(manager.tlsID()); err != nil {
				return err
			}
		}
		if err := manager.persistApps(); err != nil {
			return err
		}
		return manager.stopIfUnusedUnlocked()
	})
}

// Trust installs Caddy's local root CA in the host trust store.
func (m *DefaultManager) Trust() error {
	if _, err := m.shell.Exec(builder.NewCommand("docker", "inspect", caddyContainer)); err != nil {
		return errors.New("kool proxy is not running; run kool start first")
	}
	certificate, err := os.CreateTemp("", "kool-proxy-root-*.crt")
	if err != nil {
		return err
	}
	path := certificate.Name()
	if err = certificate.Close(); err != nil {
		return err
	}
	defer func() { _ = os.Remove(path) }()
	if err = m.shell.Interactive(builder.NewCommand("docker", "cp"), caddyContainer+":/var/lib/caddy/data/caddy/pki/authorities/local/root.crt", path); err != nil {
		return fmt.Errorf("could not export proxy root certificate; start an HTTPS proxy route first: %w", err)
	}

	return m.trustFile(path)
}

func (m *DefaultManager) trustFile(path string) error {
	switch runtime.GOOS {
	case "windows":
		return m.shell.Interactive(builder.NewCommand("certutil", "-user", "-addstore", "Root"), path)
	case "darwin":
		return m.shell.Interactive(builder.NewCommand("sudo", "security", "add-trusted-cert", "-d", "-r", "trustRoot", "-k", "/Library/Keychains/System.keychain"), path)
	case "linux":
		destination := "/usr/local/share/ca-certificates/kool-proxy.crt"
		if err := m.shell.Interactive(builder.NewCommand("sudo", "cp"), path, destination); err != nil {
			return err
		}
		return m.shell.Interactive(builder.NewCommand("sudo", "update-ca-certificates"))
	default:
		return fmt.Errorf("automatic proxy trust is not supported on %s", runtime.GOOS)
	}
}

// Aliases lists the current project's configured aliases without contacting Docker or Caddy.
func (m *DefaultManager) Aliases() ([]Alias, error) {
	cfg, err := m.loadConfig()
	if err != nil || cfg == nil {
		return nil, err
	}
	var aliases []Alias
	seen := make(map[string]bool)
	project := m.project()
	for _, route := range cfg.Routes {
		if seen[route.Service] {
			continue
		}
		aliases = append(aliases, Alias{Project: project, Service: route.Service, Network: cfg.Network, Name: m.alias(route.Service)})
		seen[route.Service] = true
	}
	return aliases, nil
}

func (m *DefaultManager) loadConfig() (*config, error) {
	parsed, err := parser.LoadKoolYaml(m.env.Get("PWD"))
	if errors.Is(err, parser.ErrKoolYmlNotFound) {
		return nil, nil
	}
	if err != nil || parsed.Proxy == nil {
		return nil, err
	}
	domain, err := template.Substitute(parsed.Proxy.Domain, os.LookupEnv)
	domain = strings.TrimSuffix(strings.TrimSpace(domain), ".")
	if err != nil || domain == "" {
		if err == nil {
			err = errors.New("proxy.domain cannot be empty")
		}
		return nil, err
	}
	if strings.Contains(domain, "://") {
		return nil, errors.New("proxy.domain must be a hostname without a URL scheme")
	}
	network := parsed.Proxy.Network
	if network == "" {
		network = m.env.Get("KOOL_GLOBAL_NETWORK")
	}
	if network == "" {
		network = defaultNetwork
	}
	if network, err = template.Substitute(network, os.LookupEnv); err != nil {
		return nil, err
	}
	if network == caddyAdminNet {
		return nil, fmt.Errorf("proxy.network %q is reserved for proxy administration", network)
	}

	cfg := &config{Domain: domain, HTTPS: parsed.Proxy.HTTPS, Network: network}
	for service, routeConfig := range parsed.Proxy.Routes {
		if len(routeConfig.Ports) == 0 {
			return nil, fmt.Errorf("proxy route %s requires at least one port", service)
		}
		if len(routeConfig.Hosts) == 0 {
			routeConfig.Hosts = []string{"@", "*"}
		}
		var hosts []string
		for _, host := range routeConfig.Hosts {
			var resolvedHost string
			if resolvedHost, err = template.Substitute(host, os.LookupEnv); err != nil {
				return nil, err
			}
			resolvedHost = strings.TrimSpace(resolvedHost)
			if resolvedHost == "" {
				return nil, fmt.Errorf("proxy route %s contains an empty host", service)
			}
			hosts = append(hosts, resolvedHost)
		}
		listenPorts := make(map[int]bool)
		for _, portMapping := range routeConfig.Ports {
			var resolved string
			if resolved, err = template.Substitute(portMapping, os.LookupEnv); err != nil {
				return nil, err
			}
			parts := strings.SplitN(resolved, ":", 2)
			if len(parts) != 2 {
				return nil, fmt.Errorf("proxy route %s must use listen:target", service)
			}
			listen, listenErr := strconv.Atoi(strings.TrimSpace(parts[0]))
			target, targetErr := strconv.Atoi(strings.TrimSpace(parts[1]))
			if listenErr != nil || targetErr != nil || listen < 1 || listen > 65535 || target < 1 || target > 65535 {
				return nil, fmt.Errorf("proxy route %s has invalid ports %q", service, resolved)
			}
			if listen == 2019 {
				return nil, fmt.Errorf("proxy route %s cannot listen on reserved admin port 2019", service)
			}
			if listenPorts[listen] {
				return nil, fmt.Errorf("proxy route %s maps listen port %d more than once", service, listen)
			}
			listenPorts[listen] = true
			cfg.Routes = append(cfg.Routes, route{Service: service, Listen: listen, Target: target, Hosts: hosts, HTTPS: cfg.HTTPS})
		}
	}
	sort.Slice(cfg.Routes, func(i, j int) bool {
		if cfg.Routes[i].Service == cfg.Routes[j].Service {
			if cfg.Routes[i].Listen == cfg.Routes[j].Listen {
				return cfg.Routes[i].Target < cfg.Routes[j].Target
			}
			return cfg.Routes[i].Listen < cfg.Routes[j].Listen
		}
		return cfg.Routes[i].Service < cfg.Routes[j].Service
	})
	bindings := make(map[string]string)
	for _, route := range cfg.Routes {
		for _, host := range m.routeHosts(route) {
			host = strings.ToLower(strings.TrimSuffix(host, "."))
			binding := fmt.Sprintf("%d:%s", route.Listen, host)
			if service := bindings[binding]; service != "" && service != route.Service {
				return nil, fmt.Errorf("proxy routes %s and %s both use %s", service, route.Service, binding)
			}
			bindings[binding] = route.Service
		}
	}
	return cfg, nil
}

func (m *DefaultManager) createAliasOverride(network string, routes []route) (string, error) {
	file, err := os.CreateTemp("", "kool-proxy-*.yml")
	if err != nil {
		return "", err
	}

	var content strings.Builder
	content.WriteString("services:\n")
	written := make(map[string]bool)
	for _, route := range routes {
		if written[route.Service] {
			continue
		}
		fmt.Fprintf(&content, "  %q:\n    ports: !reset []\n    networks:\n      %q:\n        aliases:\n          - %q\n", route.Service, defaultNetwork, m.alias(route.Service))
		written[route.Service] = true
	}
	fmt.Fprintf(&content, "networks:\n  %q:\n    name: %q\n    external: true\n", defaultNetwork, network)
	if _, err = file.WriteString(content.String()); err == nil {
		err = file.Close()
	} else {
		_ = file.Close()
	}
	if err != nil {
		_ = os.Remove(file.Name())
		return "", err
	}

	separator := m.env.Get("COMPOSE_PATH_SEPARATOR")
	if separator == "" {
		separator = string(os.PathListSeparator)
	}
	composeFiles := environment.ComposeFiles(m.env, m.env.Get("PWD"))
	composeFiles = append(composeFiles, file.Name())
	m.env.Set("COMPOSE_FILE", strings.Join(composeFiles, separator))
	return file.Name(), nil
}

func (m *DefaultManager) ensureCaddy(network string, routes []route) (err error) {
	inspect := builder.NewCommand("docker", "inspect", "--format", "{{.State.Running}}", caddyContainer)
	running, err := m.shell.Exec(inspect)
	bindings := make(map[int][]string)
	var preservedApps []byte
	var preservedAppsExist bool
	var preservedNetworks []string
	var originalBindings map[int][]string
	expanding := false
	defer func() {
		if err == nil || !expanding {
			return
		}
		_ = m.shell.Interactive(builder.NewCommand("docker", "rm", "--force"), caddyContainer)
		rollbackErr := m.createCaddy(originalBindings)
		if rollbackErr == nil {
			rollbackErr = m.connectCaddyNetworks(preservedNetworks)
		}
		if rollbackErr == nil {
			rollbackErr = m.waitForCaddy()
		}
		if rollbackErr == nil && preservedAppsExist {
			rollbackErr = m.restoreApps(preservedApps, true)
		}
		err = errors.Join(err, rollbackErr)
	}()
	if err == nil {
		if running != "true" {
			if err = m.shell.Interactive(builder.NewCommand("docker", "start"), caddyContainer); err != nil {
				return err
			}
			running = "true"
		}
		if err = m.ensureAdminNetworkPriority(); err != nil {
			return err
		}
		compatibility, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}|{{json .Config.Entrypoint}}|{{json .Config.Cmd}}", caddyContainer))
		if inspectErr != nil {
			return inspectErr
		}
		expectedCommand := `["/bin/sh"]|["-c","` + strings.ReplaceAll(caddyStartCmd, `"`, `\"`) + `"]`
		if !strings.Contains(compatibility, `"`+caddyAdminNet+`"`) || !strings.HasSuffix(compatibility, expectedCommand) {
			if err = m.waitForCaddy(); err != nil {
				return err
			}
			if preservedApps, preservedAppsExist, err = m.snapshotApps(); err != nil {
				return err
			}
			if preservedAppsExist {
				if err = m.persistAppsSnapshot(preservedApps); err != nil {
					return err
				}
			}
			bindingsJSON, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .HostConfig.PortBindings}}", caddyContainer))
			if inspectErr != nil {
				return inspectErr
			}
			bindings = parsePortBindings(bindingsJSON)
			originalBindings = copyPortBindings(bindings)
			delete(bindings, 2019)
			networks, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", caddyContainer))
			if inspectErr != nil {
				return inspectErr
			}
			preservedNetworks = parseDockerObjectKeys(networks)
			if err = m.shell.Interactive(builder.NewCommand("docker", "rm", "--force"), caddyContainer); err != nil {
				return err
			}
			expanding = true
			err = errors.New("legacy proxy container removed")
		} else {
			for _, route := range routes {
				if _, portErr := m.shell.Exec(builder.NewCommand("docker", "port", caddyContainer), fmt.Sprintf("%d/tcp", route.Listen)); portErr == nil {
					if len(bindings[route.Listen]) == 0 {
						bindings[route.Listen] = []string{fmt.Sprintf("%d:%d", route.Listen, route.Listen)}
					}
					continue
				}
				if preservedApps, preservedAppsExist, err = m.snapshotApps(); err != nil {
					return err
				}
				if preservedAppsExist {
					if err = m.persistAppsSnapshot(preservedApps); err != nil {
						return err
					}
				}
				bindingsJSON, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .HostConfig.PortBindings}}", caddyContainer))
				if inspectErr != nil {
					return inspectErr
				}
				bindings = parsePortBindings(bindingsJSON)
				originalBindings = copyPortBindings(bindings)
				delete(bindings, 2019)
				networks, inspectErr := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", caddyContainer))
				if inspectErr != nil {
					return inspectErr
				}
				preservedNetworks = parseDockerObjectKeys(networks)
				if err = m.shell.Interactive(builder.NewCommand("docker", "rm", "--force"), caddyContainer); err != nil {
					return err
				}
				expanding = true
				err = errors.New("proxy listener expansion required")
				break
			}
		}
	}
	if err != nil {
		for _, route := range routes {
			if len(bindings[route.Listen]) == 0 {
				bindings[route.Listen] = []string{fmt.Sprintf("%d:%d", route.Listen, route.Listen)}
			}
		}
		if err = m.createCaddy(bindings); err != nil {
			return err
		}
	} else if running != "true" {
		if err = m.shell.Interactive(builder.NewCommand("docker", "start"), caddyContainer); err != nil {
			return err
		}
	}
	networks, err := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", "{{json .NetworkSettings.Networks}}", caddyContainer))
	if err != nil {
		return err
	}
	if !strings.Contains(networks, `"`+network+`"`) {
		if err = m.shell.Interactive(builder.NewCommand("docker", "network", "connect", network), caddyContainer); err != nil {
			return err
		}
	}
	for _, previousNetwork := range preservedNetworks {
		if previousNetwork == caddyAdminNet || previousNetwork == network {
			continue
		}
		if err = m.shell.Interactive(builder.NewCommand("docker", "network", "connect", previousNetwork), caddyContainer); err != nil {
			return err
		}
	}

	for _, route := range routes {
		if _, err = m.shell.Exec(builder.NewCommand("docker", "port", caddyContainer), fmt.Sprintf("%d/tcp", route.Listen)); err != nil {
			return fmt.Errorf("kool proxy does not publish port %d; remove %s and retry", route.Listen, caddyContainer)
		}
	}
	if err = m.waitForCaddy(); err != nil {
		return err
	}
	if preservedAppsExist {
		if err = m.restoreApps(preservedApps, true); err != nil {
			return err
		}
	}
	expanding = false
	return nil
}

func (m *DefaultManager) createCaddy(bindings map[int][]string) error {
	configPath, err := m.ensureBaseConfig()
	if err != nil {
		return err
	}
	if _, err = m.shell.Exec(builder.NewCommand("docker", "network", "inspect", caddyAdminNet)); err != nil {
		if err = m.shell.Interactive(builder.NewCommand("docker", "network", "create"), caddyAdminNet); err != nil {
			return err
		}
	}
	// Docker publishes ports on the default-gateway network. Keep administration
	// on that network even when application networks sort before it by name.
	args := []string{"run", "-d", "--name", caddyContainer, "--restart", "unless-stopped", "--network", "name=" + caddyAdminNet + ",gw-priority=1", "--network-alias", caddyAdminHost, "-p", "127.0.0.1:2019:2019"}
	var sortedPorts []int
	for port := range bindings {
		if port == 2019 {
			continue
		}
		sortedPorts = append(sortedPorts, port)
	}
	sort.Ints(sortedPorts)
	for _, port := range sortedPorts {
		for _, binding := range bindings[port] {
			args = append(args, "-p", binding)
		}
	}
	// Mount the directory so atomic configuration replacements are visible on restart.
	args = append(args, "-v", filepath.Dir(configPath)+":/etc/kool-proxy:ro", "-v", caddyVolume+":/var/lib/caddy", "-e", "XDG_CONFIG_HOME=/var/lib/caddy/config", "-e", "XDG_DATA_HOME=/var/lib/caddy/data", "--entrypoint", "/bin/sh", caddyImage, "-c", caddyStartCmd)
	return m.shell.Interactive(builder.NewCommand("docker"), args...)
}

func (m *DefaultManager) connectCaddyNetworks(networks []string) error {
	for _, network := range networks {
		if network == caddyAdminNet {
			continue
		}
		if err := m.shell.Interactive(builder.NewCommand("docker", "network", "connect", network), caddyContainer); err != nil {
			return err
		}
	}
	return nil
}

// Repair previously created proxies in place, preserving the address Caddy is
// listening on. This does not restart any application containers.
func (m *DefaultManager) ensureAdminNetworkPriority() error {
	raw, err := m.shell.Exec(builder.NewCommand("docker", "inspect", "--format", `{{json (index .NetworkSettings.Networks "kool_proxy_admin")}}`, caddyContainer))
	if err != nil {
		return err
	}
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "null" {
		return nil
	}
	var network struct {
		IPAddress  string
		GwPriority int
	}
	if err = json.Unmarshal([]byte(raw), &network); err != nil {
		return err
	}
	if network.GwPriority >= 1 || network.IPAddress == "" {
		return nil
	}
	if err = m.shell.Interactive(builder.NewCommand("docker", "network", "disconnect", caddyAdminNet), caddyContainer); err != nil {
		return err
	}
	connect := builder.NewCommand("docker", "network", "connect", "--ip", network.IPAddress, "--alias", caddyAdminHost)
	if err = m.shell.Interactive(connect.Copy(), "--gw-priority", "1", caddyAdminNet, caddyContainer); err != nil {
		rollbackErr := m.shell.Interactive(connect, caddyAdminNet, caddyContainer)
		return errors.Join(fmt.Errorf("proxy administration requires Docker 28 or newer for gateway priority: %w", err), rollbackErr)
	}
	return nil
}

func (m *DefaultManager) waitForCaddy() error {
	for attempt := 0; attempt < 30; attempt++ {
		response, err := m.request(http.MethodGet, m.adminURL+"/config/", nil)
		if err == nil {
			_ = response.Body.Close()
			if response.StatusCode < 500 {
				return nil
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	return errors.New("kool proxy did not become ready")
}

func copyPortBindings(bindings map[int][]string) map[int][]string {
	copy := make(map[int][]string, len(bindings))
	for port, specs := range bindings {
		copy[port] = append([]string(nil), specs...)
	}
	return copy
}

func parsePortBindings(raw string) map[int][]string {
	result := make(map[int][]string)
	var bindings map[string][]struct {
		HostIP   string `json:"HostIp"`
		HostPort string `json:"HostPort"`
	}
	if json.Unmarshal([]byte(raw), &bindings) != nil {
		return result
	}
	for key, published := range bindings {
		port, err := strconv.Atoi(strings.TrimSuffix(key, "/tcp"))
		if err != nil {
			continue
		}
		for _, binding := range published {
			spec := binding.HostPort + ":" + strconv.Itoa(port)
			if binding.HostIP != "" {
				hostIP := binding.HostIP
				if strings.Contains(hostIP, ":") && !strings.HasPrefix(hostIP, "[") {
					hostIP = "[" + hostIP + "]"
				}
				spec = hostIP + ":" + spec
			}
			result[port] = append(result[port], spec)
		}
	}
	return result
}

func parseDockerObjectKeys(raw string) []string {
	var object map[string]interface{}
	if json.Unmarshal([]byte(raw), &object) != nil {
		return nil
	}
	keys := make([]string, 0, len(object))
	for key := range object {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (m *DefaultManager) ensureBaseConfig() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	directory := filepath.Join(home, ".kool", "proxy")
	path := filepath.Join(directory, "caddy.json")
	apps := json.RawMessage(`{"http":{"servers":{}},"tls":{"automation":{"policies":[]}}}`)
	content, err := os.ReadFile(path)
	if err == nil {
		var saved struct {
			Apps json.RawMessage `json:"apps"`
		}
		if err = json.Unmarshal(content, &saved); err != nil {
			return "", fmt.Errorf("could not read saved proxy configuration: %w", err)
		}
		if len(saved.Apps) > 0 && string(saved.Apps) != "null" {
			apps = saved.Apps
		}
	} else if !os.IsNotExist(err) {
		return "", err
	}
	if err = writeProxyConfig(path, apps); err != nil {
		return "", err
	}
	return path, nil
}

// persistApps saves only the apps accepted by Caddy, never its volume's autosave
// or admin settings. Tests using an isolated Admin API do not write host state.
func (m *DefaultManager) persistApps() error {
	if m.adminURL != caddyAdminURL {
		return nil
	}
	apps, exists, err := m.snapshotApps()
	if err != nil {
		return err
	}
	if !exists {
		apps = []byte(`{}`)
	}
	return m.persistAppsSnapshot(apps)
}

func (m *DefaultManager) persistAppsSnapshot(apps []byte) error {
	if m.adminURL != caddyAdminURL {
		return nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	return writeProxyConfig(filepath.Join(home, ".kool", "proxy", "caddy.json"), apps)
}

func writeProxyConfig(path string, apps json.RawMessage) error {
	var parsed map[string]interface{}
	if err := json.Unmarshal(apps, &parsed); err != nil || parsed == nil {
		return errors.New("proxy apps configuration must be a JSON object")
	}
	content, err := json.Marshal(map[string]interface{}{
		"admin": map[string]interface{}{
			"listen":  caddyAdminHost + ":2019",
			"origins": []string{"127.0.0.1:2019", "localhost:2019", caddyAdminHost + ":2019"},
		},
		"apps": apps,
	})
	if err != nil {
		return err
	}
	directory := filepath.Dir(path)
	if err = os.MkdirAll(directory, 0700); err != nil {
		return err
	}
	if err = os.Chmod(directory, 0700); err != nil {
		return err
	}
	file, err := os.CreateTemp(directory, "caddy-*.json")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(file.Name()) }()
	if _, err = file.Write(content); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Sync(); err != nil {
		_ = file.Close()
		return err
	}
	if err = file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (m *DefaultManager) register(route route) error {
	_, err := m.registerWithResult(route)
	return err
}

func (m *DefaultManager) registerWithResult(route route) (created bool, err error) {
	err = m.withConfigLock(func() error {
		created, err = m.registerUnlocked(route)
		return err
	})
	return
}

func (m *DefaultManager) registerUnlocked(route route) (bool, error) {
	serverID := "kool-" + strconv.Itoa(route.Listen)
	serverURL := m.adminURL + "/config/apps/http/servers/" + serverID
	routeConfig := map[string]interface{}{
		"@id":   m.routeID(route),
		"match": []interface{}{map[string]interface{}{"host": m.routeHosts(route)}},
		"handle": []interface{}{map[string]interface{}{
			"@id":       m.projectMarker() + "-" + m.routeID(route) + "-" + m.generation,
			"handler":   "reverse_proxy",
			"upstreams": []interface{}{map[string]string{"dial": m.alias(route.Service) + ":" + strconv.Itoa(route.Target)}},
		}},
		"terminal": true,
	}
	response, err := m.request(http.MethodGet, serverURL, nil)
	if err != nil {
		return false, err
	}
	status := response.StatusCode
	serverMissing := status == http.StatusNotFound
	if status >= 400 && !serverMissing {
		defer func() { _ = response.Body.Close() }()
		return false, responseError(response)
	}
	if serverMissing {
		if err = response.Body.Close(); err != nil {
			return false, err
		}
	} else {
		var responseBody []byte
		if responseBody, err = io.ReadAll(response.Body); err != nil {
			_ = response.Body.Close()
			return false, err
		}
		if err = response.Body.Close(); err != nil {
			return false, err
		}
		serverMissing = bytes.Equal(bytes.TrimSpace(responseBody), []byte("null"))
		if !serverMissing {
			if err = m.reconfigureListenerMode(serverURL, responseBody, route); err != nil {
				return false, err
			}
		}
	}
	if serverMissing {
		// Create the server with its listener mode and route in one change: each
		// change replaces Caddy's admin server, which can drop the next request.
		server := caddyServerConfig(route)
		server["routes"] = []interface{}{routeConfig}
		serverBody, _ := json.Marshal(server)
		response, err = m.request(http.MethodPost, serverURL, serverBody)
		if err != nil {
			return false, err
		}
		defer func() { _ = response.Body.Close() }()
		if response.StatusCode >= 400 {
			return false, responseError(response)
		}
		return true, nil
	}
	if route.HTTPS {
		if err = m.setTLSPolicy(serverURL); err != nil {
			return false, err
		}
	} else if err = m.disableAutomaticHTTPS(serverURL); err != nil {
		return false, err
	}
	return m.upsertRouteUnlocked(serverURL, routeConfig)
}

func (m *DefaultManager) upsertRouteUnlocked(serverURL string, routeConfig map[string]interface{}) (bool, error) {
	routesURL := serverURL + "/routes"
	response, err := m.request(http.MethodGet, routesURL, nil)
	if err != nil {
		return false, err
	}
	if response.StatusCode >= 400 && response.StatusCode != http.StatusNotFound {
		defer func() { _ = response.Body.Close() }()
		return false, responseError(response)
	}

	var routes []json.RawMessage
	if response.StatusCode != http.StatusNotFound {
		if err = json.NewDecoder(response.Body).Decode(&routes); err != nil && err != io.EOF {
			_ = response.Body.Close()
			return false, err
		}
	}
	if err = response.Body.Close(); err != nil {
		return false, err
	}

	routeBody, _ := json.Marshal(routeConfig)
	routeID, _ := routeConfig["@id"].(string)
	var incoming caddyRouteMetadata
	_ = json.Unmarshal(routeBody, &incoming)
	for _, existing := range routes {
		var metadata caddyRouteMetadata
		if json.Unmarshal(existing, &metadata) != nil || m.routeBelongsToProject(metadata) {
			continue
		}
		if metadata.ID == routeID || hostSetsOverlap(routeMetadataHosts(metadata), routeMetadataHosts(incoming)) {
			return false, fmt.Errorf("proxy listener host conflict with route %s", metadata.ID)
		}
	}
	replaced := false
	for index, existing := range routes {
		var metadata caddyRouteMetadata
		if json.Unmarshal(existing, &metadata) == nil && metadata.ID == routeID {
			routes[index] = routeBody
			replaced = true
			break
		}
	}
	if !replaced {
		routes = append(routes, routeBody)
	}
	routes = orderCaddyRoutes(routes)
	body, _ := json.Marshal(routes)
	response, err = m.request(http.MethodPatch, routesURL, body)
	if err != nil {
		return false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 {
		return false, responseError(response)
	}
	return !replaced, nil
}

func hostSetsOverlap(first, second []string) bool {
	normalized := make(map[string]bool, len(first))
	for _, host := range first {
		normalized[strings.ToLower(strings.TrimSuffix(host, "."))] = true
	}
	for _, host := range second {
		host = strings.ToLower(strings.TrimSuffix(host, "."))
		if normalized[host] {
			return true
		}
	}
	return false
}

type caddyRouteMetadata struct {
	ID    string `json:"@id"`
	Match []struct {
		Hosts []string `json:"host"`
	} `json:"match"`
	Handle []struct {
		ID        string `json:"@id"`
		Upstreams []struct {
			Dial string `json:"dial"`
		} `json:"upstreams"`
	} `json:"handle"`
}

func (m *DefaultManager) reconcileRoutes(desiredRoutes []route) error {
	return m.withConfigLock(func() error {
		return m.reconcileRoutesUnlocked(desiredRoutes)
	})
}

func (m *DefaultManager) reconcileRoutesUnlocked(desiredRoutes []route) error {
	desired := make(map[string]bool, len(desiredRoutes))
	for _, route := range desiredRoutes {
		desired[m.routeID(route)] = true
	}
	return m.filterProjectRoutesUnlocked(func(route caddyRouteMetadata) bool {
		return !desired[route.ID]
	})
}

func (m *DefaultManager) removeProjectRoutes(services []string) error {
	return m.withConfigLock(func() error {
		return m.removeProjectRoutesUnlocked(services)
	})
}

func (m *DefaultManager) removeProjectRoutesUnlocked(services []string) error {
	aliases := make(map[string]bool, len(services))
	for _, service := range services {
		aliases[m.alias(service)] = true
		// Also allow stopping routes created before aliases were hashed.
		aliases[m.project()+"-"+service] = true
	}
	return m.filterProjectRoutesUnlocked(func(route caddyRouteMetadata) bool {
		if len(aliases) == 0 {
			return true
		}
		for _, alias := range routeMetadataAliases(route) {
			if aliases[alias] {
				return true
			}
		}
		return false
	})
}

func (m *DefaultManager) filterProjectRoutesUnlocked(shouldRemove func(caddyRouteMetadata) bool) error {
	serversURL := m.adminURL + "/config/apps/http/servers"
	response, err := m.request(http.MethodGet, serversURL, nil)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNotFound {
		_ = response.Body.Close()
		return nil
	}
	if response.StatusCode >= 400 {
		defer func() { _ = response.Body.Close() }()
		return responseError(response)
	}
	var servers map[string]struct {
		Routes []json.RawMessage `json:"routes"`
	}
	if err = json.NewDecoder(response.Body).Decode(&servers); err != nil {
		_ = response.Body.Close()
		return err
	}
	if err = response.Body.Close(); err != nil {
		return err
	}

	for serverID, server := range servers {
		routes := server.Routes[:0]
		changed := false
		for _, rawRoute := range server.Routes {
			var metadata caddyRouteMetadata
			if json.Unmarshal(rawRoute, &metadata) == nil && m.routeBelongsToProject(metadata) && shouldRemove(metadata) {
				changed = true
				continue
			}
			routes = append(routes, rawRoute)
		}
		if !changed {
			continue
		}
		body, _ := json.Marshal(orderCaddyRoutes(routes))
		routesURL := serversURL + "/" + serverID + "/routes"
		response, err = m.request(http.MethodPatch, routesURL, body)
		if err != nil {
			return err
		}
		if response.StatusCode >= 400 {
			defer func() { _ = response.Body.Close() }()
			return responseError(response)
		}
		if err = response.Body.Close(); err != nil {
			return err
		}
	}
	return nil
}

func (m *DefaultManager) stopIfUnusedUnlocked() error {
	serversURL := m.adminURL + "/config/apps/http/servers"
	response, err := m.request(http.MethodGet, serversURL, nil)
	if err != nil {
		return err
	}
	if response.StatusCode == http.StatusNotFound {
		_ = response.Body.Close()
		return m.shell.Interactive(builder.NewCommand("docker", "stop"), caddyContainer)
	}
	if response.StatusCode >= 400 {
		defer func() { _ = response.Body.Close() }()
		return responseError(response)
	}
	var servers map[string]struct {
		Routes []json.RawMessage `json:"routes"`
	}
	if err = json.NewDecoder(response.Body).Decode(&servers); err != nil {
		_ = response.Body.Close()
		return err
	}
	if err = response.Body.Close(); err != nil {
		return err
	}
	for _, server := range servers {
		for _, rawRoute := range server.Routes {
			var metadata caddyRouteMetadata
			if json.Unmarshal(rawRoute, &metadata) != nil {
				continue
			}
			for _, handle := range metadata.Handle {
				if strings.HasPrefix(handle.ID, "kool-project-") {
					return nil
				}
			}
		}
	}
	return m.shell.Interactive(builder.NewCommand("docker", "stop"), caddyContainer)
}

func (m *DefaultManager) withConfigLock(action func() error) error {
	unlock, err := m.acquireConfigLock()
	if err != nil {
		return err
	}
	defer unlock()
	return action()
}

func (m *DefaultManager) acquireConfigLock() (func(), error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}
	directory := filepath.Join(home, ".kool", "proxy")
	if err = os.MkdirAll(directory, 0755); err != nil {
		return nil, err
	}
	lock := flock.New(filepath.Join(directory, "config.lock"))
	if err = lock.Lock(); err != nil {
		return nil, err
	}
	return func() {
		_ = lock.Close()
	}, nil
}

func (m *DefaultManager) routeBelongsToProject(route caddyRouteMetadata) bool {
	prefix := m.projectMarker() + "-"
	for _, handle := range route.Handle {
		if strings.HasPrefix(handle.ID, prefix) {
			return true
		}
	}
	return false
}

func (m *DefaultManager) projectMarker() string {
	digest := sha256.Sum256([]byte(m.project()))
	return fmt.Sprintf("kool-project-%x", digest[:8])
}

func routeMetadataAliases(route caddyRouteMetadata) []string {
	var aliases []string
	for _, handle := range route.Handle {
		for _, upstream := range handle.Upstreams {
			alias := upstream.Dial
			if separator := strings.LastIndex(alias, ":"); separator >= 0 {
				alias = alias[:separator]
			}
			aliases = append(aliases, alias)
		}
	}
	return aliases
}

func orderCaddyRoutes(routes []json.RawMessage) []json.RawMessage {
	ordered := append([]json.RawMessage(nil), routes...)
	for broad := 0; broad < len(ordered); broad++ {
		var broadMetadata caddyRouteMetadata
		if json.Unmarshal(ordered[broad], &broadMetadata) != nil || !strings.HasPrefix(broadMetadata.ID, "kool-") {
			continue
		}
		for specific := broad + 1; specific < len(ordered); specific++ {
			var specificMetadata caddyRouteMetadata
			if json.Unmarshal(ordered[specific], &specificMetadata) != nil || !strings.HasPrefix(specificMetadata.ID, "kool-") {
				continue
			}
			if routeHostsAreMoreSpecific(routeMetadataHosts(specificMetadata), routeMetadataHosts(broadMetadata)) {
				route := ordered[specific]
				copy(ordered[broad+1:specific+1], ordered[broad:specific])
				ordered[broad] = route
				broad--
				break
			}
		}
	}
	return ordered
}

func routeMetadataHosts(route caddyRouteMetadata) []string {
	var hosts []string
	for _, match := range route.Match {
		hosts = append(hosts, match.Hosts...)
	}
	return hosts
}

func routeHostsAreMoreSpecific(hosts, other []string) bool {
	return len(hosts) > 0 && hostPatternsCover(other, hosts) && !hostPatternsCover(hosts, other)
}

func hostPatternsCover(patterns, hosts []string) bool {
	for _, host := range hosts {
		covered := false
		for _, pattern := range patterns {
			if hostPatternCovers(pattern, host) {
				covered = true
				break
			}
		}
		if !covered {
			return false
		}
	}
	return true
}

func hostPatternCovers(pattern, host string) bool {
	pattern = strings.ToLower(strings.TrimSuffix(pattern, "."))
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if !strings.HasPrefix(pattern, "*.") {
		return pattern == host
	}
	pattern = strings.TrimPrefix(pattern, "*.")
	host = strings.TrimPrefix(host, "*.")
	return host == pattern || strings.HasSuffix(host, "."+pattern)
}

func caddyServerConfig(route route) map[string]interface{} {
	server := map[string]interface{}{"listen": []string{":" + strconv.Itoa(route.Listen)}, "routes": []interface{}{}}
	if route.HTTPS {
		server["tls_connection_policies"] = []interface{}{map[string]interface{}{}}
	} else {
		server["automatic_https"] = map[string]interface{}{"disable": true}
	}
	return server
}

func (m *DefaultManager) reconfigureListenerMode(serverURL string, server []byte, route route) error {
	var config struct {
		AutomaticHTTPS struct {
			Disable bool `json:"disable"`
		} `json:"automatic_https"`
		TLSConnectionPolicies json.RawMessage   `json:"tls_connection_policies"`
		Routes                []json.RawMessage `json:"routes"`
	}
	if err := json.Unmarshal(server, &config); err != nil {
		return fmt.Errorf("could not inspect proxy listener %d: %w", route.Listen, err)
	}
	hasTLS := len(config.TLSConnectionPolicies) > 0 && string(config.TLSConnectionPolicies) != "null"
	modeDiffers := route.HTTPS && config.AutomaticHTTPS.Disable || !route.HTTPS && hasTLS
	if !modeDiffers {
		return nil
	}
	for _, rawRoute := range config.Routes {
		var metadata caddyRouteMetadata
		if json.Unmarshal(rawRoute, &metadata) != nil || !m.routeBelongsToProject(metadata) {
			return fmt.Errorf("proxy listener %d cannot change protocol while another project uses it", route.Listen)
		}
	}

	var replacement map[string]interface{}
	if err := json.Unmarshal(server, &replacement); err != nil {
		return fmt.Errorf("could not inspect proxy listener %d: %w", route.Listen, err)
	}
	delete(replacement, "automatic_https")
	delete(replacement, "tls_connection_policies")
	for key, value := range caddyServerConfig(route) {
		if key != "routes" {
			replacement[key] = value
		}
	}
	body, _ := json.Marshal(replacement)
	response, err := m.request(http.MethodPatch, serverURL, body)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) disableAutomaticHTTPS(serverURL string) error {
	body, _ := json.Marshal(map[string]interface{}{"disable": true})
	response, err := m.request(http.MethodPost, serverURL+"/automatic_https", body)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) setTLSPolicy(serverURL string) error {
	url := serverURL + "/tls_connection_policies"
	response, err := m.request(http.MethodGet, url, nil)
	if err != nil {
		return err
	}
	method := http.MethodPatch
	if response.StatusCode == http.StatusNotFound {
		method = http.MethodPost
	} else if response.StatusCode >= 400 {
		defer func() { _ = response.Body.Close() }()
		return responseError(response)
	}
	_ = response.Body.Close()

	policies, _ := json.Marshal([]interface{}{map[string]interface{}{}})
	response, err = m.request(method, url, policies)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) registerTLS(routes []route) error {
	return m.withConfigLock(func() error {
		return m.registerTLSUnlocked(routes)
	})
}

func (m *DefaultManager) registerTLSUnlocked(routes []route) error {
	seen := make(map[string]bool)
	var subjects []string
	for _, route := range routes {
		if !route.HTTPS {
			continue
		}
		for _, host := range m.routeHosts(route) {
			if !seen[host] {
				subjects = append(subjects, host)
				seen[host] = true
			}
		}
	}
	if len(subjects) == 0 {
		return m.deleteRoute(m.tlsID())
	}
	sort.Strings(subjects)

	tlsURL := m.adminURL + "/config/apps/tls"
	response, err := m.request(http.MethodGet, tlsURL, nil)
	if err != nil {
		return err
	}
	if response.StatusCode >= 400 && response.StatusCode != http.StatusNotFound {
		defer func() { _ = response.Body.Close() }()
		return responseError(response)
	}
	// Caddy answers null for a missing app; a 404 means the same.
	var tlsApp map[string]interface{}
	if response.StatusCode != http.StatusNotFound {
		if err = json.NewDecoder(response.Body).Decode(&tlsApp); err != nil && err != io.EOF {
			_ = response.Body.Close()
			return err
		}
	}
	if err = response.Body.Close(); err != nil {
		return err
	}

	policy := map[string]interface{}{
		"@id":      m.tlsID(),
		"subjects": subjects,
		"issuers":  []interface{}{map[string]string{"module": "internal"}},
	}
	// Replace the policy by ID rather than appending it, so that sending this
	// write twice never leaves two policies with the same ID. PATCH replaces an
	// existing value and POST sets a missing one; neither appends.
	apps := map[string]interface{}{}
	if tlsApp != nil {
		apps["tls"] = tlsApp
	}
	policies, automation := caddyPolicies(apps)
	policies = replaceObjectByID(policies, m.tlsID(), policy, true)
	method, url, value := http.MethodPatch, tlsURL+"/automation/policies", interface{}(policies)
	if _, listExists := automation["policies"].([]interface{}); !listExists {
		automation["policies"] = policies
		method, url, value = http.MethodPatch, tlsURL, apps["tls"]
		if tlsApp == nil {
			method = http.MethodPost
		}
	}
	body, _ := json.Marshal(value)
	response, err = m.request(method, url, body)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) deleteRoute(id string) error {
	response, err := m.request(http.MethodDelete, m.adminURL+"/id/"+id, nil)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 && response.StatusCode != http.StatusNotFound {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) snapshotApps() ([]byte, bool, error) {
	response, err := m.request(http.MethodGet, m.adminURL+"/config/apps", nil)
	if err != nil {
		return nil, false, err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode == http.StatusNotFound {
		return nil, false, nil
	}
	if response.StatusCode >= 400 {
		return nil, false, responseError(response)
	}
	body, err := io.ReadAll(response.Body)
	return body, true, err
}

func (m *DefaultManager) restoreApps(snapshot []byte, existed bool) error {
	method := http.MethodPatch
	if !existed {
		method = http.MethodDelete
	}
	response, err := m.request(method, m.adminURL+"/config/apps", snapshot)
	if err != nil {
		return err
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode >= 400 && response.StatusCode != http.StatusNotFound {
		return responseError(response)
	}
	return nil
}

func (m *DefaultManager) restoreAppsIfUnchanged(committed []byte, committedExists bool, snapshot []byte, snapshotExists bool) error {
	current, currentExists, err := m.snapshotApps()
	if err != nil || currentExists != committedExists || !bytes.Equal(bytes.TrimSpace(current), bytes.TrimSpace(committed)) {
		return err
	}
	return m.restoreApps(snapshot, snapshotExists)
}

func (m *DefaultManager) rollbackGeneration(committed []byte, committedExists bool, snapshot []byte, snapshotExists bool) error {
	current, currentExists, err := m.snapshotApps()
	if err != nil {
		return err
	}
	if currentExists == committedExists && bytes.Equal(bytes.TrimSpace(current), bytes.TrimSpace(committed)) {
		return m.restoreApps(snapshot, snapshotExists)
	}
	merged, mergeErr := m.mergeGenerationRollback(current, committed, snapshot)
	if mergeErr != nil {
		return mergeErr
	}
	return m.restoreApps(merged, true)
}

func (m *DefaultManager) mergeGenerationRollback(current, committed, snapshot []byte) ([]byte, error) {
	states := make(map[string]map[string]interface{}, 3)
	for name, data := range map[string][]byte{"current": current, "committed": committed, "snapshot": snapshot} {
		state := make(map[string]interface{})
		states[name] = state
		if len(bytes.TrimSpace(data)) > 0 {
			if err := json.Unmarshal(data, &state); err != nil {
				return nil, fmt.Errorf("could not merge %s proxy state: %w", name, err)
			}
		}
	}
	currentServers := caddyServers(states["current"])
	committedServers := caddyServers(states["committed"])
	snapshotServers := caddyServers(states["snapshot"])
	previousRoutes := make(map[string]interface{})
	committedRoutes := make(map[string]interface{})
	for _, server := range snapshotServers {
		for _, route := range caddyRoutes(server) {
			previousRoutes[caddyObjectID(route)] = route
		}
	}
	for _, server := range committedServers {
		for _, route := range caddyRoutes(server) {
			committedRoutes[caddyObjectID(route)] = route
		}
	}
	failedOwnsProjectRoute := false
	newerProjectRouteExists := false
	for serverID, server := range currentServers {
		serverConfig, _ := server.(map[string]interface{})
		var routes []interface{}
		generationOwned := false
		nonGenerationRouteSurvives := false
		for _, route := range caddyRoutes(server) {
			owned := routeHasGeneration(route, m.generation)
			if owned {
				generationOwned = true
				failedOwnsProjectRoute = true
				if previous := previousRoutes[caddyObjectID(route)]; previous != nil {
					routes = append(routes, previous)
				}
				continue
			}
			nonGenerationRouteSurvives = true
			if routeBelongsToMarker(route, m.projectMarker()) {
				committedRoute, existed := committedRoutes[caddyObjectID(route)]
				newerProjectRouteExists = newerProjectRouteExists || !existed || !reflect.DeepEqual(route, committedRoute)
			}
			routes = append(routes, route)
		}
		serverConfig["routes"] = routes
		if generationOwned && !nonGenerationRouteSurvives {
			if snapshotServer, existed := snapshotServers[serverID]; existed {
				currentServers[serverID] = snapshotServer
			} else {
				delete(currentServers, serverID)
			}
		}
	}
	currentPolicies, currentAutomation := caddyPolicies(states["current"])
	committedPolicies, _ := caddyPolicies(states["committed"])
	snapshotPolicies, _ := caddyPolicies(states["snapshot"])
	currentPolicy, currentPresent := objectByID(currentPolicies, m.tlsID())
	committedPolicy, committedPresent := objectByID(committedPolicies, m.tlsID())
	if failedOwnsProjectRoute && !newerProjectRouteExists && currentPresent == committedPresent && reflect.DeepEqual(currentPolicy, committedPolicy) {
		replacement, replacementPresent := objectByID(snapshotPolicies, m.tlsID())
		currentAutomation["policies"] = replaceObjectByID(currentPolicies, m.tlsID(), replacement, replacementPresent)
	}
	return json.Marshal(states["current"])
}

func nestedMap(parent map[string]interface{}, keys ...string) map[string]interface{} {
	current := parent
	for _, key := range keys {
		next, _ := current[key].(map[string]interface{})
		if next == nil {
			next = make(map[string]interface{})
			current[key] = next
		}
		current = next
	}
	return current
}

func caddyServers(apps map[string]interface{}) map[string]interface{} {
	return nestedMap(apps, "http", "servers")
}

func caddyRoutes(server interface{}) []interface{} {
	config, _ := server.(map[string]interface{})
	routes, _ := config["routes"].([]interface{})
	return routes
}

func caddyObjectID(object interface{}) string {
	config, _ := object.(map[string]interface{})
	id, _ := config["@id"].(string)
	return id
}

func routeHasGeneration(route interface{}, generation string) bool {
	config, _ := route.(map[string]interface{})
	handles, _ := config["handle"].([]interface{})
	for _, handle := range handles {
		if strings.HasSuffix(caddyObjectID(handle), "-"+generation) {
			return true
		}
	}
	return false
}

func routeBelongsToMarker(route interface{}, marker string) bool {
	config, _ := route.(map[string]interface{})
	handles, _ := config["handle"].([]interface{})
	for _, handle := range handles {
		if strings.HasPrefix(caddyObjectID(handle), marker+"-") {
			return true
		}
	}
	return false
}

func caddyPolicies(apps map[string]interface{}) ([]interface{}, map[string]interface{}) {
	automation := nestedMap(apps, "tls", "automation")
	policies, _ := automation["policies"].([]interface{})
	return policies, automation
}

func objectByID(objects []interface{}, id string) (interface{}, bool) {
	for _, object := range objects {
		if caddyObjectID(object) == id {
			return object, true
		}
	}
	return nil, false
}

func replaceObjectByID(objects []interface{}, id string, replacement interface{}, replacementPresent bool) []interface{} {
	result := make([]interface{}, 0, len(objects)+1)
	replaced := false
	for _, object := range objects {
		if caddyObjectID(object) == id {
			// Caddy before 2.11 accepts duplicate IDs; keep only one.
			if replacementPresent && !replaced {
				result = append(result, replacement)
			}
			replaced = true
			continue
		}
		result = append(result, object)
	}
	if !replaced && replacementPresent {
		result = append(result, replacement)
	}
	return result
}

func (m *DefaultManager) request(method, url string, body []byte) (*http.Response, error) {
	for attempt := 1; ; attempt++ {
		request, err := http.NewRequest(method, url, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		request.Header.Set("Content-Type", "application/json")
		// Each configuration change replaces Caddy's admin server, and the old
		// server closes the connections it served, so never reuse one.
		request.Close = true
		response, err := m.http.Do(request)
		// The old server can also drop a new connection before it reads the
		// request on it.
		dropped := errors.Is(err, io.EOF) || errors.Is(err, syscall.ECONNRESET)
		if !dropped || attempt == 2 {
			return response, err
		}
		time.Sleep(100 * time.Millisecond)
	}
}

func (m *DefaultManager) alias(service string) string {
	// A separator distinguishes pairs such as (app-web, api) and (app, web-api).
	digest := sha256.Sum256([]byte(m.project() + "\x00" + service))
	return fmt.Sprintf("kool-%x", digest[:8])
}

func (m *DefaultManager) routeID(route route) string {
	return fmt.Sprintf("kool-%s-%s-%d-%d", m.project(), route.Service, route.Listen, route.Target)
}

func (m *DefaultManager) tlsID() string {
	return "kool-" + m.project() + "-tls"
}

func (m *DefaultManager) routeHosts(route route) []string {
	base := m.env.Get("KOOL_PROXY_HOST")
	seen := make(map[string]bool)
	var hosts []string
	for _, host := range route.Hosts {
		switch {
		case host == "@":
			host = base
		case host == "*":
			host = "*." + base
		case !strings.Contains(host, "."):
			host += "." + base
		}
		if !seen[host] {
			hosts = append(hosts, host)
			seen[host] = true
		}
	}
	return hosts
}

func (m *DefaultManager) project() string {
	if m.projectOverride != "" {
		return m.projectOverride
	}
	if project := m.env.Get("KOOL_WORKSPACE_PROJECT"); project != "" && m.env.IsTrue("KOOL_WORKSPACE") {
		return project
	}
	if project := m.env.Get("KOOL_WORKSPACE_SOURCE_PROJECT"); project != "" {
		return project
	}
	if project := m.env.Get("COMPOSE_PROJECT_NAME"); project != "" {
		return project
	}
	return m.env.Get("KOOL_NAME")
}

func responseError(response *http.Response) error {
	body, _ := io.ReadAll(response.Body)
	return fmt.Errorf("caddy Admin API returned %s: %s", response.Status, strings.TrimSpace(string(body)))
}
