package proxy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/network"
	"kool-dev/kool/core/shell"
)

type nativeManager struct{ *DefaultManager }

// Local defaults to Go. Keep Caddy available to retire existing routes.
func Local(sh shell.Shell, env environment.EnvStorage) Manager {
	m := NewManager(sh, env).(*DefaultManager)
	if env.Get("KOOL_PROXY_DRIVER") == "caddy" {
		return m
	}
	return &nativeManager{m}
}

type binding struct {
	Project, Service, Address, Network string
	Hosts                              []string
	Certificate, Key                   []byte `json:",omitempty"`
}

func publish(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".pending-")
	if err != nil {
		return err
	}
	defer func() { _ = os.Remove(f.Name()) }()
	_, err = f.Write(data)
	if err = errors.Join(err, f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

func edgeRoot() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".kool", "edge"), nil
}

func (m *nativeManager) Trust() error {
	root, err := edgeRoot()
	if err != nil {
		return err
	}
	path := filepath.Join(root, "ca.crt")
	if _, err = os.Stat(path); err != nil {
		return errors.New("start an HTTPS proxy route first")
	}
	return m.trustFile(path)
}

func (m *nativeManager) Prepare(services []string) (func(bool) error, error) {
	cfg, err := m.loadConfig()
	if err != nil || cfg == nil {
		return func(bool) error { return nil }, err
	}
	routes := slices.DeleteFunc(slices.Clone(cfg.Routes), func(r route) bool { return len(services) > 0 && !slices.Contains(services, r.Service) })
	previous := m.env.Get("COMPOSE_FILE")
	var file string
	if len(routes) > 0 {
		if err = network.NewHandler(m.shell).HandleGlobalNetwork(cfg.Network); err != nil {
			return nil, err
		}
		file, err = m.createAliasOverride(cfg.Network, routes)
		if err != nil {
			return nil, err
		}
	}
	cleanup := func() {
		if file != "" {
			m.env.Set("COMPOSE_FILE", previous)
			_ = os.Remove(file)
		}
	}
	var changes []change
	err = m.withConfigLock(func() error {
		var e error
		changes, e = m.update(m.project(), services, routes, cfg.Network)
		if e != nil {
			return errors.Join(e, rollback(changes))
		}
		return nil
	})
	if err != nil {
		cleanup()
		return nil, err
	}
	return func(success bool) error {
		cleanup()
		if success {
			return nil
		}
		return m.withConfigLock(func() error { return rollback(changes) })
	}, nil
}

func (m *nativeManager) Remove(services []string) error {
	return m.RemoveProject(m.project(), services)
}
func (m *nativeManager) RemoveProject(project string, services []string) error {
	return m.withConfigLock(func() error { _, err := m.update(project, services, nil, ""); return err })
}

type change struct {
	port          int
	path          string
	before, after []byte
}

func rollback(changes []change) error {
	var err error
	for _, c := range changes {
		current, e := os.ReadFile(c.path)
		if e != nil {
			err = errors.Join(err, e)
			continue
		}
		if bytes.Equal(current, c.after) {
			err = errors.Join(err, c.apply(c.before))
		}
	}
	return err
}

func privateDir(path string) error {
	if err := os.MkdirAll(path, 0700); err != nil {
		return err
	}
	st, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !st.IsDir() || runtime.GOOS != "windows" && st.Mode().Perm()&0077 != 0 {
		return fmt.Errorf("unsafe proxy directory %s", path)
	}
	return nil
}

func (m *nativeManager) update(project string, services []string, routes []route, networkName string) ([]change, error) {
	root, err := edgeRoot()
	if err != nil {
		return nil, err
	}
	if err = privateDir(root); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	ports := map[int][]binding{}
	for _, entry := range entries {
		if n, e := strconv.Atoi(entry.Name()); e == nil && n > 0 && n <= 65535 && strconv.Itoa(n) == entry.Name() {
			ports[n] = nil
		}
	}
	for _, r := range routes {
		b := binding{Project: project, Service: r.Service, Network: networkName, Address: fmt.Sprintf("%s:%d", m.alias(r.Service), r.Target), Hosts: m.routeHosts(r)}
		if r.HTTPS {
			b.Certificate, b.Key, err = leaf(root, b.Hosts)
			if err != nil {
				return nil, err
			}
		}
		ports[r.Listen] = append(ports[r.Listen], b)
	}
	var changes []change
	for port, add := range ports {
		dir := filepath.Join(root, strconv.Itoa(port))
		if err = privateDir(dir); err != nil {
			return changes, err
		}
		c := change{port: port, path: filepath.Join(dir, "table")}
		c.before, err = os.ReadFile(c.path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return changes, err
		}
		var rows []binding
		if len(c.before) > 0 {
			if err = json.Unmarshal(c.before, &rows); err != nil {
				return changes, fmt.Errorf("read %s: %w", c.path, err)
			}
		}
		n := len(rows)
		rows = slices.DeleteFunc(rows, func(b binding) bool {
			return b.Project == project && (len(services) == 0 || slices.Contains(services, b.Service))
		})
		if len(rows) == n && len(add) == 0 {
			continue
		}
		rows = append(rows, add...)
		if len(rows) > 0 {
			seen := map[string]bool{}
			for _, b := range rows {
				if (len(b.Key) > 0) != (len(rows[0].Key) > 0) {
					return changes, fmt.Errorf("cannot mix HTTP and HTTPS on port %d", port)
				}
				for _, host := range b.Hosts {
					host = strings.TrimSuffix(strings.ToLower(host), ".")
					if seen[host] {
						return changes, fmt.Errorf("%s:%d already registered", host, port)
					}
					seen[host] = true
				}
			}
			c.after, err = json.Marshal(rows)
			if err != nil {
				return changes, err
			}
		}
		changes = append(changes, c)
		if err = c.apply(c.after); err != nil {
			return changes, err
		}
	}
	return changes, nil
}

func docker(args ...string) error {
	if out, e := exec.Command("docker", args...).CombinedOutput(); e != nil {
		return fmt.Errorf("docker %s: %w: %s", args[0], e, out)
	}
	return nil
}

func (c change) apply(data []byte) error {
	name, dir := listenerName(c.port), filepath.Dir(c.path)
	var rows []binding
	if len(data) > 0 {
		if err := json.Unmarshal(data, &rows); err != nil {
			return err
		}
	}
	var state []struct {
		Config struct {
			Labels map[string]string
			Image  string
		}
		State           struct{ Running bool }
		NetworkSettings struct{ Networks map[string]any }
	}
	raw, err := exec.Command("docker", "container", "inspect", name).Output()
	exists := err == nil
	if exists {
		if json.Unmarshal(raw, &state) != nil || len(state) != 1 || state[0].Config.Labels["dev.kool.routes"] != dir {
			return fmt.Errorf("foreign container %s", name)
		}
	}
	if err = publish(c.path, data); err != nil {
		return err
	}
	if len(rows) == 0 {
		if exists {
			return docker("rm", "-f", name)
		}
		return nil
	}
	tag, err := listenerImage()
	if err != nil {
		return err
	}
	https := strconv.FormatBool(len(rows[0].Key) > 0)
	if exists && (state[0].Config.Image != tag || state[0].Config.Labels["dev.kool.https"] != https) {
		if err = docker("rm", "-f", name); err != nil {
			return err
		}
		exists = false
	}
	connected := map[string]any{}
	if !exists {
		uid := max(0, os.Getuid())
		if security, _ := exec.Command("docker", "info", "--format", "{{.SecurityOptions}}").Output(); bytes.Contains(security, []byte("rootless")) {
			uid = 0
		}
		if err = docker("run", "-d", "--name", name, "--user", strconv.Itoa(uid),
			"--label", "dev.kool.routes="+dir, "--label", "dev.kool.https="+https,
			"--read-only", "--cap-drop=ALL", "--restart", "unless-stopped", "-e", "HTTPS="+https,
			"-v", dir+":/routes:ro", "-p", fmt.Sprintf("127.0.0.1:%d:8080", c.port),
			"--network", rows[0].Network, tag); err != nil {
			return err
		}
		connected[rows[0].Network] = true
	} else {
		connected = state[0].NetworkSettings.Networks
		if !state[0].State.Running {
			if err = docker("start", name); err != nil {
				return err
			}
		}
	}
	wanted := map[string]bool{}
	for _, b := range rows {
		if _, ok := connected[b.Network]; !ok && !wanted[b.Network] {
			if err = docker("network", "connect", b.Network, name); err != nil {
				return err
			}
		}
		wanted[b.Network] = true
	}
	for n := range connected {
		if !wanted[n] {
			if err = docker("network", "disconnect", n, name); err != nil {
				return err
			}
		}
	}
	return nil
}
