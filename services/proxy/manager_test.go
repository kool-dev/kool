package proxy

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
)

func TestLoadConfig(t *testing.T) {
	workDir := t.TempDir()
	content := `proxy:
  domain: app.localhost
  network: shared
  routes:
    app:
      ports: ["80:8080", "8080:8081"]
      hosts: ["@", "*"]
    node:
      ports: ["3001:3001"]
`
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	config, err := manager.loadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if config.Domain != "app.localhost" || config.Network != "shared" || len(config.Routes) != 3 {
		t.Fatalf("unexpected proxy config: %#v", config)
	}
	if config.Routes[0].Service != "app" || config.Routes[0].Listen != 80 || config.Routes[0].Target != 8080 || len(config.Routes[0].Hosts) != 2 {
		t.Errorf("unexpected app route: %#v", config.Routes[0])
	}
	if config.Routes[2].Service != "node" || len(config.Routes[2].Hosts) != 2 || config.Routes[2].Hosts[0] != "@" || config.Routes[2].Hosts[1] != "*" {
		t.Errorf("expected node route to default to base and wildcard hosts, got %#v", config.Routes[2])
	}
}

func TestRouteHosts(t *testing.T) {
	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_PROXY_HOST", "task-a.workspace.app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	hosts := manager.routeHosts(route{Hosts: []string{"@", "*", "api", "admin.example.test"}})
	expected := []string{
		"task-a.workspace.app.localhost",
		"*.task-a.workspace.app.localhost",
		"api.task-a.workspace.app.localhost",
		"admin.example.test",
	}
	if strings.Join(hosts, ",") != strings.Join(expected, ",") {
		t.Errorf("expected hosts %v, got %v", expected, hosts)
	}
}

func TestLoadConfigRejectsInvalidRoute(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte("proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: [invalid]\n      hosts: ['@']\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	if _, err := manager.loadConfig(); err == nil || !strings.Contains(err.Error(), "listen:target") {
		t.Fatalf("expected route format error, got %v", err)
	}
}

func TestLoadConfigRejectsEquivalentResolvedHosts(t *testing.T) {
	workDir := t.TempDir()
	content := "proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: ['80:80']\n      hosts: ['@']\n    node:\n      ports: ['80:3001']\n      hosts: ['app.localhost']\n"
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	if _, err := manager.loadConfig(); err == nil || !strings.Contains(err.Error(), "both use 80:app.localhost") {
		t.Fatalf("expected equivalent host conflict, got %v", err)
	}
}

func TestLoadConfigRejectsReservedAdminNetwork(t *testing.T) {
	workDir := t.TempDir()
	content := "proxy:\n  domain: app.localhost\n  network: kool_proxy_admin\n  routes:\n    app:\n      ports: ['80:80']\n"
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	if _, err := manager.loadConfig(); err == nil || !strings.Contains(err.Error(), "reserved for proxy administration") {
		t.Fatalf("expected reserved network error, got %v", err)
	}
}

func TestLoadConfigRejectsReservedAdminPort(t *testing.T) {
	workDir := t.TempDir()
	content := "proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: ['2019:8080']\n"
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte(content), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	if _, err := manager.loadConfig(); err == nil || !strings.Contains(err.Error(), "reserved admin port 2019") {
		t.Fatalf("expected reserved port error, got %v", err)
	}
}

func TestAlias(t *testing.T) {
	longPrefix := strings.Repeat("a", 80)
	tests := []struct {
		name, project, service string
	}{
		{"ordinary", "example", "app"},
		{"different service", "example", "node"},
		{"different project", "other", "app"},
		{"63 characters", strings.Repeat("p", 59), "app"},
		{"64 characters", strings.Repeat("p", 60), "app"},
		{"reported workspace", "exlink-workspace-lattice-special-education-category-e6bb1c8c", "app"},
		{"generated worktree", "studio-manager-workspace-feature-stack-per-workt-cfc96ee3039502a6-12345678", "app"},
		{"long project a", longPrefix + "a", "app"},
		{"long project b", longPrefix + "b", "app"},
		{"long service a", "example", longPrefix + "a"},
		{"long service b", "example", longPrefix + "b"},
		{"both long", longPrefix, longPrefix},
		{"underscore", "example_project", "web_app"},
		{"normalization collision", "example-project", "web_app"},
		{"dot", "example.project", "app"},
		{"leading hyphen", "-example", "app"},
		{"trailing hyphen", "example", "app-"},
		{"unicode", "例子", "应用"},
		{"empty", "", ""},
		{"uppercase", "Example", "App"},
		{"numeric", "123", "456"},
		{"ambiguous pair a", "example-web", "app"},
		{"ambiguous pair b", "example", "web-app"},
		{"truncated pair a", longPrefix + "-web", "app"},
		{"truncated pair b", longPrefix, "web-app"},
	}
	label := regexp.MustCompile(`^kool-[0-9a-f]{16}$`)
	seen := make(map[string]string)
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			manager := testRouteManager("", test.project, "app.localhost")
			alias := manager.alias(test.service)
			if !label.MatchString(alias) {
				t.Fatalf("invalid DNS label %q (%d bytes)", alias, len(alias))
			}
			if again := testRouteManager("", test.project, "other.localhost").alias(test.service); again != alias {
				t.Errorf("alias is not deterministic: %q != %q", again, alias)
			}
			if previous, exists := seen[alias]; exists {
				t.Errorf("alias collision with %s: %q", previous, alias)
			}
			seen[alias] = test.name
		})
	}
}

func TestAliasMatchesDockerAndCaddy(t *testing.T) {
	for _, test := range []struct {
		name, project, service string
	}{
		{"ordinary", "example", "app"},
		{"workspace", "exlink-workspace-lattice-special-education-category-e6bb1c8c", "app"},
		{"generated worktree", "studio-manager-workspace-feature-stack-per-workt-cfc96ee3039502a6-12345678", "app"},
		{"long service", "example", strings.Repeat("service", 20)},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			state, server := newCaddyRouteState(t)
			manager := testRouteManager(server.URL, "source", "workspace.app.localhost")
			manager.env.Set("KOOL_WORKSPACE", "true")
			manager.env.Set("KOOL_WORKSPACE_PROJECT", test.project)
			workDir := t.TempDir()
			manager.env.Set("PWD", workDir)
			if err := os.WriteFile(filepath.Join(workDir, "compose.yml"), []byte("services: {}\n"), 0644); err != nil {
				t.Fatal(err)
			}
			proxyRoute := route{Service: test.service, Listen: 80, Target: 8080, Hosts: []string{"@"}}
			file, err := manager.createAliasOverride(defaultNetwork, []route{proxyRoute})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Remove(file) })
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			alias := manager.alias(test.service)
			if len(alias) > 63 || !strings.Contains(string(content), fmt.Sprintf("          - %q\n", alias)) {
				t.Fatalf("expected DNS-safe alias %q in Compose override:\n%s", alias, content)
			}
			mustRegister(t, manager, proxyRoute)
			state.requireUpstream(t, "kool-80", manager.routeID(proxyRoute), alias+":8080")
			if routes := state.routes["kool-80"]; len(routes) != 1 || !strings.Contains(string(routes[0]), `"workspace.app.localhost"`) {
				t.Fatalf("browser hostname changed: %s", routes)
			}
		})
	}
}

func TestCreateAliasOverride(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "compose.yml"), []byte("services: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("KOOL_NAME", "example")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	file, err := manager.createAliasOverride("kool_global", []route{{Service: "app", Listen: 80, Target: 80}, {Service: "app", Listen: 8080, Target: 3000}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(file) })
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "kool-2c16ea1198025827") || !strings.Contains(string(content), "kool_global") {
		t.Errorf("unexpected alias override:\n%s", content)
	}
	if strings.Count(string(content), `"app":`) != 1 {
		t.Errorf("expected one service override for multiple routes, got:\n%s", content)
	}
	if !strings.Contains(env.Get("COMPOSE_FILE"), file) {
		t.Errorf("expected COMPOSE_FILE to include %s, got %s", file, env.Get("COMPOSE_FILE"))
	}
}

func TestCreateAliasOverrideMapsCustomExternalNetwork(t *testing.T) {
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "compose.yml"), []byte("services: {}\nnetworks:\n  kool_global:\n    external: true\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("KOOL_NAME", "example")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)

	file, err := manager.createAliasOverride("my_network", []route{{Service: "app", Listen: 80, Target: 80}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(file) })
	content, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, expected := range []string{`"kool_global":`, `name: "my_network"`, "external: true"} {
		if !strings.Contains(string(content), expected) {
			t.Errorf("expected override to contain %q, got:\n%s", expected, content)
		}
	}
	if strings.Contains(string(content), `"my_network":`) {
		t.Errorf("custom network name must not be used as an undeclared Compose key:\n%s", content)
	}
}

type failingProxyShell struct {
	shell.FakeShell
}

func (s *failingProxyShell) Interactive(builder.Command, ...string) error {
	return errors.New("proxy startup failed")
}

func TestPrepareRestoresComposeFile(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		t.Error("startup failure must not reach the Admin API")
		response.WriteHeader(http.StatusInternalServerError)
	}))
	t.Cleanup(server.Close)
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte("proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: ['80:80']\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("COMPOSE_FILE", "compose.yml:compose.dev.yml")
	manager := NewManager(&failingProxyShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL

	cleanup, err := manager.Prepare([]string{"app"})
	t.Cleanup(func() { _ = cleanup(false) })
	if err == nil {
		t.Fatal("expected fake shell to fail while ensuring Caddy")
	}
	_ = cleanup(false)
	if value := env.Get("COMPOSE_FILE"); value != "compose.yml:compose.dev.yml" {
		t.Fatalf("expected COMPOSE_FILE to be restored, got %q", value)
	}
}

func TestPrepareReconcilesWhenProxyRoutesBecomeEmpty(t *testing.T) {
	state, server := newCaddyRouteState(t)
	workDir := t.TempDir()
	configPath := filepath.Join(workDir, "kool.yml")
	if err := os.WriteFile(configPath, []byte("proxy:\n  domain: app.localhost\n  routes: {}\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("COMPOSE_PROJECT_NAME", "example")
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL
	mustRegister(t, manager, route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@", "*"}})

	cleanup, err := manager.Prepare(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = cleanup(true); err != nil {
		t.Fatal(err)
	}
	state.requireRoutes(t, "kool-80", nil)
}

func TestRegisterWorkspaceRoute(t *testing.T) {
	serverCreated := false
	var events []string
	var registered map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes"):
			_, _ = response.Write([]byte(`[]`))
		case request.Method == http.MethodGet:
			if !serverCreated {
				_, _ = response.Write([]byte("null"))
				return
			}
			_, _ = response.Write([]byte(`{"listen":[":80"],"routes":[]}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/kool-80"):
			serverCreated = true
			events = append(events, "server")
			body, _ := io.ReadAll(request.Body)
			var server struct {
				Routes []map[string]interface{} `json:"routes"`
			}
			_ = json.Unmarshal(body, &server)
			if len(server.Routes) == 1 {
				registered = server.Routes[0]
			}
			return
		case request.Method == http.MethodDelete:
			response.WriteHeader(http.StatusNotFound)
			return
		case request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/routes"):
			if !serverCreated {
				http.Error(response, "server was not created", http.StatusInternalServerError)
				return
			}
			events = append(events, "route")
			body, _ := io.ReadAll(request.Body)
			var routes []map[string]interface{}
			_ = json.Unmarshal(body, &routes)
			registered = routes[0]
			return
		}
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_WORKSPACE", "true")
	env.Set("KOOL_WORKSPACE_NAME", "task-a")
	env.Set("KOOL_WORKSPACE_PROJECT", "example-workspace-task-a")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL

	env.Set("KOOL_PROXY_HOST", "task-a.workspace.app.localhost")
	if err := manager.register(route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@", "*"}}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(events, ",") != "server" {
		t.Errorf("expected the route to be registered with the new server, got %v", events)
	}
	encoded, _ := json.Marshal(registered)
	result := string(encoded)
	for _, expected := range []string{"task-a.workspace.app.localhost", "*.task-a.workspace.app.localhost", "kool-1c11a4b25a7f4f2e:8080"} {
		if !strings.Contains(result, expected) {
			t.Errorf("expected registered route to contain %q, got %s", expected, result)
		}
	}
}

func TestCaddyHTTPServerDisablesAutomaticHTTPS(t *testing.T) {
	server := caddyServerConfig(route{Listen: 3001})
	automaticHTTPS, ok := server["automatic_https"].(map[string]interface{})
	if !ok || automaticHTTPS["disable"] != true {
		t.Errorf("expected HTTP server to disable automatic HTTPS, got %#v", server)
	}
	if _, exists := server["tls_connection_policies"]; exists {
		t.Errorf("did not expect HTTP server to configure TLS, got %#v", server)
	}
}

func TestCaddyHTTPSServerPreservesTLSConfiguration(t *testing.T) {
	server := caddyServerConfig(route{Listen: 3001, HTTPS: true})
	if _, exists := server["tls_connection_policies"]; !exists {
		t.Errorf("expected HTTPS server to configure TLS, got %#v", server)
	}
	if _, exists := server["automatic_https"]; exists {
		t.Errorf("did not expect HTTPS server to disable automatic HTTPS, got %#v", server)
	}
}

func TestRegisterRouteWithExistingServer(t *testing.T) {
	serverPostCalled := false
	routePostCalled := false
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes"):
			_, _ = response.Write([]byte(`[]`))
		case request.Method == http.MethodGet:
			_, _ = response.Write([]byte(`{"listen":[":80"],"routes":[]}`))
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/kool-80"):
			serverPostCalled = true
		case request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/routes"):
			routePostCalled = true
		}
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_NAME", "example")
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL

	if err := manager.register(route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}}); err != nil {
		t.Fatal(err)
	}
	if serverPostCalled {
		t.Error("did not expect an existing server to be recreated")
	}
	if !routePostCalled {
		t.Error("expected route to be registered on the existing server")
	}
}

func TestRegisterRouteReportsWhetherRouteWasCreated(t *testing.T) {
	state, server := newCaddyRouteState(t)
	manager := testRouteManager(server.URL, "example", "app.localhost")
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}

	created, err := manager.registerWithResult(proxyRoute)
	if err != nil {
		t.Fatal(err)
	}
	if !created {
		t.Error("expected first registration to report a newly created route")
	}
	created, err = manager.registerWithResult(proxyRoute)
	if err != nil {
		t.Fatal(err)
	}
	if created {
		t.Error("expected repeated registration to report an existing route")
	}
	state.requireRoutes(t, "kool-80", []string{"kool-example-app-80-80"})
}

func TestRouteGenerationDistinguishesConcurrentPreparations(t *testing.T) {
	state, server := newCaddyRouteState(t)
	first := testRouteManager(server.URL, "example", "app.localhost")
	second := testRouteManager(server.URL, "example", "app.localhost")
	first.generation = "first"
	second.generation = "second"
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, first, proxyRoute)
	mustRegister(t, second, proxyRoute)

	raw := state.routes["kool-80"][0]
	if !strings.Contains(string(raw), "-second") || strings.Contains(string(raw), "-first") {
		t.Fatalf("expected latest preparation generation in route marker, got %s", raw)
	}
}

func TestRollbackGenerationRemovesOnlyFailedConcurrentRoutes(t *testing.T) {
	state, server := newCaddyRouteState(t)
	failed := testRouteManager(server.URL, "failed", "failed.localhost")
	failed.generation = "failed-generation"
	succeeded := testRouteManager(server.URL, "succeeded", "succeeded.localhost")
	succeeded.generation = "succeeded-generation"
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, failed, proxyRoute)
	mustRegister(t, succeeded, proxyRoute)

	if err := failed.rollbackGeneration([]byte(`{}`), true, []byte(`{}`), true); err != nil {
		t.Fatal(err)
	}
	state.requireRoutes(t, "kool-80", []string{"kool-succeeded-app-80-80"})
}

func TestRollbackGenerationRestoresPreviousRouteAfterConcurrentUpdate(t *testing.T) {
	state, server := newCaddyRouteState(t)
	failed := testRouteManager(server.URL, "app", "app.localhost")
	failed.generation = "previous"
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, failed, proxyRoute)
	snapshot, _, err := failed.snapshotApps()
	if err != nil {
		t.Fatal(err)
	}

	failed.generation = "failed"
	mustRegister(t, failed, proxyRoute)
	committed, _, err := failed.snapshotApps()
	if err != nil {
		t.Fatal(err)
	}
	other := testRouteManager(server.URL, "other", "other.localhost")
	other.generation = "other"
	mustRegister(t, other, proxyRoute)

	if err = failed.rollbackGeneration(committed, true, snapshot, true); err != nil {
		t.Fatal(err)
	}
	state.requireRoutes(t, "kool-80", []string{"kool-app-app-80-80", "kool-other-app-80-80"})
	if !strings.Contains(string(state.routes["kool-80"][0]), "-previous") {
		t.Fatalf("expected previous route generation to be restored, got %s", state.routes["kool-80"][0])
	}
}

func TestMergeGenerationRollbackPreservesFieldsAndRestoresProtocolAndTLS(t *testing.T) {
	manager := testRouteManager("", "app", "app.localhost")
	manager.generation = "failed"
	current := []byte(`{
  "http":{"servers":{"kool-80":{"listen":[":80"],"tls_connection_policies":[{}],"routes":[{"@id":"route","handle":[{"@id":"marker-failed"}]}]}}},
  "tls":{"automation":{"policies":[]}},
  "unrelated":{"keep":true}
}`)
	committed := append([]byte(nil), current...)
	snapshot := []byte(`{
  "http":{"servers":{"kool-80":{"listen":[":80"],"automatic_https":{"disable":true},"routes":[{"@id":"route","handle":[{"@id":"marker-previous"}]}]}}},
  "tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["app.localhost"]}]}},
  "unrelated":{"keep":true}
}`)

	merged, err := manager.mergeGenerationRollback(current, committed, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	result := string(merged)
	for _, expected := range []string{`"listen":[":80"]`, `"automatic_https":{"disable":true}`, `"marker-previous"`, `"kool-app-tls"`, `"unrelated":{"keep":true}`} {
		if !strings.Contains(result, expected) {
			t.Errorf("expected merged state to preserve or restore %s, got %s", expected, result)
		}
	}
	for _, unexpected := range []string{`"tls_connection_policies"`, `"marker-failed"`} {
		if strings.Contains(result, unexpected) {
			t.Errorf("did not expect merged state to contain %s, got %s", unexpected, result)
		}
	}
}

func TestMergeGenerationRollbackPreservesSharedListenerAndNewerTLS(t *testing.T) {
	manager := testRouteManager("", "app", "app.localhost")
	manager.generation = "failed"
	marker := manager.projectMarker()
	current := []byte(strings.ReplaceAll(`{
  "http":{"servers":{"kool-443":{"listen":[":443"],"tls_connection_policies":[{}],"routes":[
    {"@id":"app-route","handle":[{"@id":"PROJECT_MARKER-app-route-newer"}]},
    {"@id":"other-route","handle":[{"@id":"other-project-route"}]}
  ]}}},
  "tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["new.localhost"]}]}}
}`, "PROJECT_MARKER", marker))
	committed := []byte(strings.ReplaceAll(`{
  "http":{"servers":{"kool-443":{"listen":[":443"],"tls_connection_policies":[{}],"routes":[
    {"@id":"app-route","handle":[{"@id":"PROJECT_MARKER-app-route-failed"}]}
  ]}}},
  "tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["new.localhost"]}]}}
}`, "PROJECT_MARKER", marker))
	snapshot := []byte(`{
  "http":{"servers":{"kool-443":{"listen":[":443"],"automatic_https":{"disable":true},"routes":[]}}},
  "tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["old.localhost"]}]}}
}`)

	merged, err := manager.mergeGenerationRollback(current, committed, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	result := string(merged)
	for _, expected := range []string{`"tls_connection_policies":[{}]`, `"new.localhost"`, marker + `-app-route-newer`, `"other-project-route"`} {
		if !strings.Contains(result, expected) {
			t.Errorf("expected concurrent state %s to be preserved, got %s", expected, result)
		}
	}
	if strings.Contains(result, "old.localhost") || strings.Contains(result, "automatic_https") {
		t.Errorf("did not expect stale protocol or TLS state to be restored, got %s", result)
	}
}

func TestMergeGenerationRollbackRestoresTLSWithUnchangedProjectRoute(t *testing.T) {
	manager := testRouteManager("", "app", "app.localhost")
	manager.generation = "failed"
	marker := manager.projectMarker()
	unchanged := `{"@id":"existing","handle":[{"@id":"` + marker + `-existing-old"}]}`
	failed := `{"@id":"failed","handle":[{"@id":"` + marker + `-failed-failed"}]}`
	current := []byte(`{"http":{"servers":{"kool-443":{"routes":[` + unchanged + `,` + failed + `,{"@id":"other","handle":[{"@id":"other-new"}]}]}}},"tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["failed.localhost"]}]}}}`)
	committed := []byte(`{"http":{"servers":{"kool-443":{"routes":[` + unchanged + `,` + failed + `]}}},"tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["failed.localhost"]}]}}}`)
	snapshot := []byte(`{"http":{"servers":{"kool-443":{"routes":[` + unchanged + `]}}},"tls":{"automation":{"policies":[{"@id":"kool-app-tls","subjects":["previous.localhost"]}]}}}`)

	merged, err := manager.mergeGenerationRollback(current, committed, snapshot)
	if err != nil {
		t.Fatal(err)
	}
	result := string(merged)
	if !strings.Contains(result, "previous.localhost") || strings.Contains(result, "failed.localhost") {
		t.Fatalf("expected prior TLS policy to be restored despite unchanged project route, got %s", result)
	}
}

func TestRegisterRouteRejectsHostClaimedByAnotherProject(t *testing.T) {
	_, server := newCaddyRouteState(t)
	first := testRouteManager(server.URL, "first", "app.localhost")
	second := testRouteManager(server.URL, "second", "app.localhost")
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, first, proxyRoute)

	err := second.register(proxyRoute)
	if err == nil || !strings.Contains(err.Error(), "host conflict") {
		t.Fatalf("expected cross-project host conflict, got %v", err)
	}
}

func TestRegisterRouteRejectsHostConflictOnReplacement(t *testing.T) {
	state, server := newCaddyRouteState(t)
	first := testRouteManager(server.URL, "first", "first.localhost")
	second := testRouteManager(server.URL, "second", "second.localhost")
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, first, proxyRoute)
	mustRegister(t, second, proxyRoute)
	before := string(state.routes["kool-80"][0])
	first.env.Set("KOOL_PROXY_HOST", "second.localhost")
	if err := first.register(proxyRoute); err == nil || !strings.Contains(err.Error(), "host conflict") {
		t.Fatalf("expected replacement to reject another project's host, got %v", err)
	}
	if string(state.routes["kool-80"][0]) != before {
		t.Fatal("rejected replacement must preserve the existing route")
	}
}

func TestCreateAliasOverrideIncludesDefaultComposeOverride(t *testing.T) {
	workDir := t.TempDir()
	for _, name := range []string{"compose.yaml", "compose.override.yaml"} {
		if err := os.WriteFile(filepath.Join(workDir, name), []byte("services: {}\n"), 0644); err != nil {
			t.Fatal(err)
		}
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	file, err := manager.createAliasOverride("kool_global", []route{{Service: "app"}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Remove(file) })
	expected := strings.Join([]string{filepath.Join(workDir, "compose.yaml"), filepath.Join(workDir, "compose.override.yaml"), file}, string(os.PathListSeparator))
	if got := env.Get("COMPOSE_FILE"); got != expected {
		t.Fatalf("expected base, default override, then proxy override: %q, got %q", expected, got)
	}
}

type proxyRoundTripFunc func(*http.Request) (*http.Response, error)

func (f proxyRoundTripFunc) RoundTrip(request *http.Request) (*http.Response, error) {
	return f(request)
}

func TestPersistAppsSavesAcceptedConfiguration(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	apps := `{"http":{"servers":{"saved":{"routes":[]}}},"tls":{"automation":{"policies":[]}}}`
	manager.http.Transport = proxyRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		if request.Method != http.MethodGet || request.URL.String() != caddyAdminURL+"/config/apps" {
			t.Fatalf("unexpected persistence request: %s %s", request.Method, request.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(apps))}, nil
	})
	if err := manager.persistApps(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), ".kool", "proxy", "caddy.json"))
	if err != nil {
		t.Fatal(err)
	}
	var saved struct {
		Apps json.RawMessage `json:"apps"`
	}
	if err = json.Unmarshal(content, &saved); err != nil || string(saved.Apps) != apps {
		t.Fatalf("expected accepted apps to be saved, got %s (error %v)", content, err)
	}
}

func TestPrepareMigratesOnlyRequestedServiceAliases(t *testing.T) {
	for _, success := range []bool{true, false} {
		t.Run(fmt.Sprintf("success=%v", success), func(t *testing.T) {
			t.Setenv("HOME", t.TempDir())
			state, server := newCaddyRouteState(t)
			project := "studio-manager-workspace-feature-stack-per-workt-cfc96ee3039502a6-12345678"
			manager := testRouteManager(server.URL, project, "app.localhost")
			other := testRouteManager(server.URL, "other", "other.localhost")
			appRoute := route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}}
			nodeRoute := route{Service: "node", Listen: 3001, Target: 3001, Hosts: []string{"@"}}
			mustRegister(t, manager, appRoute)
			mustRegister(t, manager, nodeRoute)
			mustRegister(t, other, appRoute)
			for serverID, routes := range state.routes {
				for index, raw := range routes {
					legacy := strings.ReplaceAll(string(raw), manager.alias("app")+":8080", project+"-app:8080")
					legacy = strings.ReplaceAll(legacy, manager.alias("node")+":3001", project+"-node:3001")
					legacy = strings.ReplaceAll(legacy, other.alias("app")+":8080", "other-app:8080")
					state.routes[serverID][index] = json.RawMessage(legacy)
				}
			}

			workDir := t.TempDir()
			manager.env.Set("PWD", workDir)
			config := "proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: ['80:8080']\n      hosts: ['@']\n    node:\n      ports: ['3001:3001']\n      hosts: ['@']\n"
			if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte(config), 0644); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(workDir, "compose.yml"), []byte("services: {}\n"), 0644); err != nil {
				t.Fatal(err)
			}
			aliases, err := manager.Aliases()
			if err != nil || len(aliases) != 2 {
				t.Fatalf("expected two configured aliases, got %v (error %v)", aliases, err)
			}
			endpoint, err := url.Parse(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			manager.http.Transport = proxyRoundTripFunc(func(request *http.Request) (*http.Response, error) {
				request.URL.Scheme, request.URL.Host = endpoint.Scheme, endpoint.Host
				return http.DefaultTransport.RoundTrip(request)
			})
			finish, err := manager.Prepare([]string{"app"})
			t.Cleanup(func() { _ = finish(false) })
			if err != nil {
				t.Fatal(err)
			}
			override := manager.env.Get("COMPOSE_FILE")
			files := strings.Split(override, string(os.PathListSeparator))
			content, err := os.ReadFile(files[len(files)-1])
			if err != nil || !strings.Contains(string(content), fmt.Sprintf("- %q", aliases[0].Name)) {
				t.Fatalf("Compose must use the displayed alias: %s (error %v)", content, err)
			}
			state.requireUpstream(t, "kool-80", manager.routeID(appRoute), aliases[0].Name+":8080")
			if err = finish(success); err != nil {
				t.Fatal(err)
			}
			appAlias := aliases[0].Name
			if !success {
				appAlias = project + "-app"
			}
			state.requireUpstream(t, "kool-80", manager.routeID(appRoute), appAlias+":8080")
			state.requireUpstream(t, "kool-3001", manager.routeID(nodeRoute), project+"-node:3001")
			state.requireUpstream(t, "kool-80", other.routeID(appRoute), "other-app:8080")
			if manager.env.Get("COMPOSE_FILE") != "" {
				t.Fatal("preparation must restore COMPOSE_FILE")
			}
		})
	}
}

func TestPreparePersistsRoutesAndRollbackRemovesThem(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	_, server := newCaddyRouteState(t)
	workDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(workDir, "kool.yml"), []byte("proxy:\n  domain: app.localhost\n  routes:\n    app:\n      ports: ['80:80']\n"), 0644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", workDir)
	env.Set("COMPOSE_PROJECT_NAME", "example")
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	endpoint, err := url.Parse(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	// Exercise production persistence while routing all HTTP to the mock server.
	manager.http.Transport = proxyRoundTripFunc(func(request *http.Request) (*http.Response, error) {
		request.URL.Scheme, request.URL.Host = endpoint.Scheme, endpoint.Host
		return http.DefaultTransport.RoundTrip(request)
	})
	finish, err := manager.Prepare([]string{"app"})
	t.Cleanup(func() { _ = finish(false) })
	if err != nil {
		t.Fatal(err)
	}
	if err = finish(true); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(os.Getenv("HOME"), ".kool", "proxy", "caddy.json")
	content, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(content), "kool-example-app-80-80") {
		t.Fatalf("successful preparation must save routes: %s (error %v)", content, err)
	}
	if err = manager.Remove(nil); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(content), "kool-example-app-80-80") {
		t.Fatalf("removal must save configuration without stopped routes: %s (error %v)", content, err)
	}
	finish, err = manager.Prepare([]string{"app"})
	t.Cleanup(func() { _ = finish(false) })
	if err != nil {
		t.Fatal(err)
	}
	if err = finish(false); err != nil {
		t.Fatal(err)
	}
	content, err = os.ReadFile(path)
	if err != nil || strings.Contains(string(content), "kool-example-app-80-80") {
		t.Fatalf("rollback must not leave saved provisional routes: %s (error %v)", content, err)
	}
}

func TestRegisterRouteRejectsPartiallyOverlappingHosts(t *testing.T) {
	_, server := newCaddyRouteState(t)
	first := testRouteManager(server.URL, "first", "app.localhost")
	second := testRouteManager(server.URL, "second", "app.localhost")
	mustRegister(t, first, route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@", "*"}})

	err := second.register(route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}})
	if err == nil || !strings.Contains(err.Error(), "host conflict") {
		t.Fatalf("expected shared exact host pattern conflict, got %v", err)
	}
}

func TestRegisterRouteChangesListenerMode(t *testing.T) {
	tests := []struct {
		name   string
		server string
		https  bool
	}{
		{name: "HTTPS on HTTP listener", server: `{"listen":[":80"],"automatic_https":{"disable":true},"routes":[]}`, https: true},
		{name: "HTTP on HTTPS listener", server: `{"listen":[":80"],"tls_connection_policies":[{}],"routes":[]}`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			listenerPatched := false
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				switch {
				case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes"):
					_, _ = response.Write([]byte(`[]`))
				case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/kool-80"):
					_, _ = response.Write([]byte(test.server))
				case request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/kool-80"):
					listenerPatched = true
				default:
					response.WriteHeader(http.StatusOK)
				}
			}))
			defer server.Close()

			env := environment.NewFakeEnvStorage()
			manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
			manager.adminURL = server.URL
			if err := manager.register(route{Service: "app", Listen: 80, Target: 8080, HTTPS: test.https}); err != nil {
				t.Fatal(err)
			}
			if !listenerPatched {
				t.Error("expected existing listener protocol to be replaced")
			}
		})
	}
}

func TestRegisterRouteRejectsListenerModeChangeUsedByAnotherProject(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		_, _ = response.Write([]byte(`{"listen":[":80"],"automatic_https":{"disable":true},"routes":[{"@id":"kool-other-app-80-80","handle":[{"@id":"kool-project-other-kool-other-app-80-80"}]}]}`))
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_NAME", "example")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL
	err := manager.register(route{Service: "app", Listen: 80, Target: 8080, HTTPS: true})
	if err == nil || !strings.Contains(err.Error(), "another project uses it") {
		t.Fatalf("expected listener ownership conflict, got %v", err)
	}
}

func TestRegisterRouteCreatesServerAfterNotFound(t *testing.T) {
	serverCreated := false
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes") && serverCreated:
			_, _ = response.Write([]byte(`[]`))
		case request.Method == http.MethodGet:
			response.WriteHeader(http.StatusNotFound)
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/kool-80"):
			serverCreated = true
		}
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_NAME", "example")
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL

	if err := manager.register(route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}}); err != nil {
		t.Fatal(err)
	}
	if !serverCreated {
		t.Error("expected a missing server to be created after a 404")
	}
}

func TestRegisterRouteResendsChangeWhenAdminDropsConnection(t *testing.T) {
	var posts []string
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodPost && strings.HasSuffix(request.URL.Path, "/kool-80"):
			body, _ := io.ReadAll(request.Body)
			posts = append(posts, string(body))
			if len(posts) > 1 {
				return
			}
			// While Caddy replaces its admin server, the old one can close a new
			// connection without answering the request on it.
			connection, _, err := response.(http.Hijacker).Hijack()
			if err != nil {
				t.Error(err)
				return
			}
			_ = connection.Close()
		case request.Method == http.MethodGet:
			response.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()

	manager := testRouteManager(server.URL, "example", "app.localhost")
	mustRegister(t, manager, route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}})
	if len(posts) != 2 || posts[0] != posts[1] || !strings.Contains(posts[1], "kool-example-app-80-8080") {
		t.Fatalf("expected the dropped server creation to be sent again unchanged, got %q", posts)
	}
}

func TestAdminRequestsDoNotReuseConnections(t *testing.T) {
	var connections, requests atomic.Int32
	server := httptest.NewUnstartedServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		requests.Add(1)
		switch {
		case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes"):
			_, _ = response.Write([]byte(`[]`))
		case request.Method == http.MethodGet:
			_, _ = response.Write([]byte(`{"listen":[":80"],"automatic_https":{"disable":true},"routes":[]}`))
		}
	}))
	server.Config.ConnState = func(_ net.Conn, state http.ConnState) {
		if state == http.StateNew {
			connections.Add(1)
		}
	}
	server.Start()
	defer server.Close()

	// Caddy closes the connections its old admin server served after each
	// configuration change, without always telling the client first.
	manager := testRouteManager(server.URL, "example", "app.localhost")
	mustRegister(t, manager, route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}})
	if requests.Load() < 2 || connections.Load() != requests.Load() {
		t.Fatalf("expected one connection per admin request, got %d connections for %d requests", connections.Load(), requests.Load())
	}
}

func TestRegisterRouteRequests(t *testing.T) {
	const serverPath = "/config/apps/http/servers/kool-80"
	newServer := []string{"GET " + serverPath, "POST " + serverPath}
	tests := []struct {
		name     string
		server   string
		https    bool
		expected []string
	}{
		{name: "new HTTP server", server: "null", expected: newServer},
		{name: "new HTTPS server", server: "null", https: true, expected: newServer},
		{name: "existing HTTP server", server: `{"listen":[":80"],"automatic_https":{"disable":true},"routes":[]}`, expected: []string{
			"GET " + serverPath, "POST " + serverPath + "/automatic_https", "GET " + serverPath + "/routes", "PATCH " + serverPath + "/routes",
		}},
		{name: "existing HTTPS server", server: `{"listen":[":80"],"tls_connection_policies":[{}],"routes":[]}`, https: true, expected: []string{
			"GET " + serverPath, "GET " + serverPath + "/tls_connection_policies", "PATCH " + serverPath + "/tls_connection_policies",
			"GET " + serverPath + "/routes", "PATCH " + serverPath + "/routes",
		}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var requests []string
			var created []byte
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				requests = append(requests, request.Method+" "+request.URL.Path)
				switch {
				case request.Method == http.MethodGet && request.URL.Path == serverPath:
					_, _ = response.Write([]byte(test.server))
				case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/routes"):
					_, _ = response.Write([]byte(`[]`))
				case request.Method == http.MethodGet && strings.HasSuffix(request.URL.Path, "/tls_connection_policies"):
					_, _ = response.Write([]byte(`[{}]`))
				case request.Method == http.MethodPost && request.URL.Path == serverPath:
					created, _ = io.ReadAll(request.Body)
				}
			}))
			defer server.Close()

			manager := testRouteManager(server.URL, "example", "app.localhost")
			createdRoute, err := manager.registerWithResult(route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}, HTTPS: test.https})
			if err != nil {
				t.Fatal(err)
			}
			if !createdRoute {
				t.Error("expected registration to report a newly created route")
			}
			if strings.Join(requests, ",") != strings.Join(test.expected, ",") {
				t.Fatalf("expected requests %v, got %v", test.expected, requests)
			}
			if test.server != "null" {
				return
			}
			var config struct {
				Listen         []string `json:"listen"`
				AutomaticHTTPS *struct {
					Disable bool `json:"disable"`
				} `json:"automatic_https"`
				TLSConnectionPolicies []interface{}     `json:"tls_connection_policies"`
				Routes                []json.RawMessage `json:"routes"`
			}
			if err = json.Unmarshal(created, &config); err != nil {
				t.Fatal(err)
			}
			if strings.Join(config.Listen, ",") != ":80" || len(config.Routes) != 1 || caddyRouteID(config.Routes[0]) != "kool-example-app-80-8080" {
				t.Fatalf("expected the new server to carry its listener and route, got %s", created)
			}
			if test.https != (config.AutomaticHTTPS == nil) || test.https != (len(config.TLSConnectionPolicies) == 1) || !test.https && !config.AutomaticHTTPS.Disable {
				t.Fatalf("expected the new server to carry its listener mode, got %s", created)
			}
		})
	}
}

func TestRegisterTLS(t *testing.T) {
	var policy map[string]interface{}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		switch {
		case request.Method == http.MethodGet:
			_, _ = response.Write([]byte(`{"automation":{"policies":[]}}`))
		case request.Method == http.MethodDelete:
			response.WriteHeader(http.StatusNotFound)
		case request.Method == http.MethodPatch && strings.HasSuffix(request.URL.Path, "/policies"):
			body, _ := io.ReadAll(request.Body)
			var policies []map[string]interface{}
			_ = json.Unmarshal(body, &policies)
			if len(policies) == 1 {
				policy = policies[0]
			}
		default:
			response.WriteHeader(http.StatusOK)
		}
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_NAME", "example")
	env.Set("KOOL_PROXY_HOST", "app.localhost")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL

	if err := manager.registerTLS([]route{
		{Service: "app", Listen: 443, Target: 80, Hosts: []string{"@", "*"}, HTTPS: true},
		{Service: "node", Listen: 3001, Target: 3001, Hosts: []string{"@"}, HTTPS: true},
	}); err != nil {
		t.Fatal(err)
	}
	encoded, _ := json.Marshal(policy)
	result := string(encoded)
	for _, expected := range []string{"kool-example-tls", "app.localhost", "*.app.localhost", "internal"} {
		if !strings.Contains(result, expected) {
			t.Errorf("expected TLS policy to contain %q, got %s", expected, result)
		}
	}
}

func TestRegisterTLSRemovesPolicyWhenHTTPSIsDisabled(t *testing.T) {
	deleted := ""
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodDelete {
			deleted = request.URL.Path
		}
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_NAME", "example")
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = server.URL
	if err := manager.registerTLS([]route{{Service: "app", Listen: 80, Target: 80}}); err != nil {
		t.Fatal(err)
	}
	if deleted != "/id/kool-example-tls" {
		t.Fatalf("expected stale project TLS policy to be deleted, got %q", deleted)
	}
}

func TestRegisterTLSReplacesPolicyByID(t *testing.T) {
	const (
		other = `{"@id":"kool-other-tls","subjects":["other.localhost"]}`
		stale = `{"@id":"kool-example-tls","subjects":["stale.localhost"]}`
	)
	tests := []struct {
		name     string
		tls      string
		notFound bool
		write    string
		others   []string
	}{
		{name: "missing app", tls: "null", write: "POST /config/apps/tls"},
		{name: "app not found", tls: "null", notFound: true, write: "POST /config/apps/tls"},
		{name: "missing automation", tls: `{}`, write: "PATCH /config/apps/tls"},
		{name: "null automation", tls: `{"automation":null}`, write: "PATCH /config/apps/tls"},
		{name: "null policies", tls: `{"automation":{"policies":null}}`, write: "PATCH /config/apps/tls"},
		{name: "other project's policy", tls: `{"automation":{"policies":[` + other + `]}}`, write: "PATCH /config/apps/tls/automation/policies", others: []string{"kool-other-tls"}},
		{name: "stale policy", tls: `{"automation":{"policies":[` + stale + `,` + other + `]}}`, write: "PATCH /config/apps/tls/automation/policies", others: []string{"kool-other-tls"}},
		{name: "duplicate policies", tls: `{"automation":{"policies":[` + stale + `,` + other + `,` + stale + `]}}`, write: "PATCH /config/apps/tls/automation/policies", others: []string{"kool-other-tls"}},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			var tlsApp interface{}
			if err := json.Unmarshal([]byte(test.tls), &tlsApp); err != nil {
				t.Fatal(err)
			}
			var writes []string
			server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
				var value interface{}
				if request.Method != http.MethodGet {
					if err := json.NewDecoder(request.Body).Decode(&value); err != nil {
						http.Error(response, err.Error(), http.StatusBadRequest)
						return
					}
					writes = append(writes, request.Method+" "+request.URL.Path)
				}
				// Model Caddy: POST sets a missing value (or appends to a list),
				// PATCH replaces an existing one.
				switch {
				case request.Method == http.MethodGet && request.URL.Path == "/config/apps/tls":
					if tlsApp == nil && test.notFound {
						response.WriteHeader(http.StatusNotFound)
						return
					}
					_ = json.NewEncoder(response).Encode(tlsApp)
					return
				case request.Method == http.MethodPost && request.URL.Path == "/config/apps/tls":
					tlsApp = value
				case request.Method == http.MethodPatch && request.URL.Path == "/config/apps/tls" && tlsApp != nil:
					tlsApp = value
				case request.URL.Path == "/config/apps/tls/automation/policies":
					app, _ := tlsApp.(map[string]interface{})
					automation, _ := app["automation"].(map[string]interface{})
					policies, exists := automation["policies"].([]interface{})
					switch {
					case request.Method == http.MethodPatch && exists:
						automation["policies"] = value
					case request.Method == http.MethodPost && exists:
						automation["policies"] = append(policies, value)
					default:
						response.WriteHeader(http.StatusNotFound)
						return
					}
				default:
					response.WriteHeader(http.StatusNotFound)
					return
				}
				if len(writes) > 1 {
					return
				}
				// Apply the first write, then close the connection without an
				// answer, so that the write is sent a second time.
				connection, _, err := response.(http.Hijacker).Hijack()
				if err != nil {
					t.Error(err)
					return
				}
				_ = connection.Close()
			}))
			defer server.Close()

			manager := testRouteManager(server.URL, "example", "first.localhost")
			proxyRoutes := []route{{Service: "app", Listen: 443, Target: 80, Hosts: []string{"@"}, HTTPS: true}}
			if err := manager.registerTLS(proxyRoutes); err != nil {
				t.Fatal(err)
			}
			if len(writes) != 2 || writes[0] != test.write || writes[1] != test.write {
				t.Fatalf("expected %s to be sent twice, got %v", test.write, writes)
			}
			manager.env.Set("KOOL_PROXY_HOST", "second.localhost")
			if err := manager.registerTLS(proxyRoutes); err != nil {
				t.Fatal(err)
			}

			encoded, _ := json.Marshal(tlsApp)
			var config struct {
				Automation struct {
					Policies []struct {
						ID       string   `json:"@id"`
						Subjects []string `json:"subjects"`
					} `json:"policies"`
				} `json:"automation"`
			}
			if err := json.Unmarshal(encoded, &config); err != nil {
				t.Fatal(err)
			}
			var others []string
			found := 0
			for _, policy := range config.Automation.Policies {
				if policy.ID != "kool-example-tls" {
					others = append(others, policy.ID)
					continue
				}
				found++
				if strings.Join(policy.Subjects, ",") != "second.localhost" {
					t.Errorf("expected the policy to be replaced, got subjects %v", policy.Subjects)
				}
			}
			if found != 1 {
				t.Fatalf("expected exactly one kool-example-tls policy, got %s", encoded)
			}
			if strings.Join(others, ",") != strings.Join(test.others, ",") {
				t.Fatalf("expected other policies %v to be preserved, got %s", test.others, encoded)
			}
		})
	}
}

func TestStopIfUnusedStopsOnlyAfterLastManagedRoute(t *testing.T) {
	state, server := newCaddyRouteState(t)
	manager := testRouteManager(server.URL, "example", "app.localhost")
	fakeShell := &shell.FakeShell{}
	manager.shell = fakeShell
	manager.generation = "test"
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@"}}
	mustRegister(t, manager, proxyRoute)

	if err := manager.stopIfUnusedUnlocked(); err != nil {
		t.Fatal(err)
	}
	if fakeShell.CalledInteractive["docker"] {
		t.Fatal("did not expect proxy to stop while a managed route remains")
	}
	state.routes["kool-80"] = nil
	if err := manager.stopIfUnusedUnlocked(); err != nil {
		t.Fatal(err)
	}
	if !fakeShell.CalledInteractive["docker"] || strings.Join(fakeShell.ArgsInteractive["docker"], " ") != "kool-proxy" {
		t.Fatalf("expected final route removal to stop proxy, got %v", fakeShell.ArgsInteractive)
	}
}

func TestRestoreAppsReplacesPreviousConfiguration(t *testing.T) {
	var method string
	var restored []byte
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		method = request.Method
		restored, _ = io.ReadAll(request.Body)
		response.WriteHeader(http.StatusOK)
	}))
	defer server.Close()

	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	manager.adminURL = server.URL
	snapshot := []byte(`{"http":{"servers":{"kool-80":{"listen":[":80"]}}}}`)
	if err := manager.restoreApps(snapshot, true); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodPatch || string(restored) != string(snapshot) {
		t.Fatalf("expected previous apps configuration to be restored, got %s %s", method, restored)
	}
}

func TestRestoreAppsDeletesConfigurationWhenPreviouslyMissing(t *testing.T) {
	method := ""
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		method = request.Method
		response.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	manager.adminURL = server.URL
	if err := manager.restoreApps(nil, false); err != nil {
		t.Fatal(err)
	}
	if method != http.MethodDelete {
		t.Fatalf("expected newly created apps configuration to be deleted, got %s", method)
	}
}

func TestBaseConfigUsesReachableAdminListener(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	path, err := manager.ensureBaseConfig()
	if err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `"listen":"kool-proxy-admin:2019"`) || !strings.Contains(string(content), `"127.0.0.1:2019"`) {
		t.Fatalf("expected admin-network listener allowing the published host endpoint, got %s", content)
	}
	if strings.Contains(string(content), "0.0.0.0") {
		t.Fatalf("admin listener must not bind application-network interfaces: %s", content)
	}
}

func TestSavedProxyConfigSurvivesStartupAndReplacesUnsafeAdmin(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	path, err := manager.ensureBaseConfig()
	if err != nil {
		t.Fatal(err)
	}
	apps := json.RawMessage(`{"http":{"servers":{"kool-80":{"listen":[":80"],"routes":[{"@id":"saved-route"}]}}}}`)
	if err = writeProxyConfig(path, apps); err != nil {
		t.Fatal(err)
	}
	// Startup must preserve apps, not a legacy config's admin settings.
	legacy := `{"admin":{"listen":"0.0.0.0:2019"},"apps":` + string(apps) + `}`
	if err = os.WriteFile(path, []byte(legacy), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = manager.ensureBaseConfig(); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), "saved-route") || strings.Contains(string(content), "0.0.0.0") {
		t.Fatalf("expected saved routes and safe admin settings on restart, got %s", content)
	}
	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("expected private saved config, info=%v err=%v", info, err)
	}
}

func TestCreateCaddyMountsConfigDirectory(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	sh := &shell.FakeShell{}
	manager := NewManager(sh, environment.NewFakeEnvStorage()).(*DefaultManager)
	if err := manager.createCaddy(map[int][]string{80: {"80:80"}}); err != nil {
		t.Fatal(err)
	}
	args := strings.Join(sh.ArgsInteractive["docker"], " ")
	if !strings.Contains(args, filepath.Join(os.Getenv("HOME"), ".kool", "proxy")+":/etc/kool-proxy:ro") {
		t.Fatalf("expected directory mount for atomic saved-config replacement, got %s", args)
	}
	if !strings.Contains(args, "--network name=kool_proxy_admin,gw-priority=1") {
		t.Fatalf("published Admin API must use the admin-network gateway: %s", args)
	}
}

type gatewayPriorityShell struct {
	shell.FakeShell
	priority     int
	failPriority bool
	commands     []string
}

func (s *gatewayPriorityShell) Exec(builder.Command, ...string) (string, error) {
	return fmt.Sprintf(`{"IPAddress":"172.19.0.2","GwPriority":%d}`, s.priority), nil
}

func (s *gatewayPriorityShell) Interactive(command builder.Command, args ...string) error {
	line := command.String() + " " + strings.Join(args, " ")
	s.commands = append(s.commands, line)
	if s.failPriority && strings.Contains(line, "--gw-priority") {
		return errors.New("gateway priority unavailable")
	}
	return nil
}

func TestEnsureAdminNetworkPriorityRepairsExistingProxy(t *testing.T) {
	sh := &gatewayPriorityShell{}
	manager := NewManager(sh, environment.NewFakeEnvStorage()).(*DefaultManager)
	if err := manager.ensureAdminNetworkPriority(); err != nil {
		t.Fatal(err)
	}
	if len(sh.commands) != 2 || !strings.Contains(sh.commands[0], "network disconnect kool_proxy_admin kool-proxy") ||
		!strings.Contains(sh.commands[1], "--ip 172.19.0.2 --alias kool-proxy-admin --gw-priority 1 kool_proxy_admin kool-proxy") {
		t.Fatalf("expected in-place repair preserving the listener IP: %v", sh.commands)
	}
}

func TestEnsureAdminNetworkPriorityLeavesConfiguredNetworkAlone(t *testing.T) {
	sh := &gatewayPriorityShell{priority: 1}
	manager := NewManager(sh, environment.NewFakeEnvStorage()).(*DefaultManager)
	if err := manager.ensureAdminNetworkPriority(); err != nil || len(sh.commands) != 0 {
		t.Fatalf("configured network must not be disconnected: err=%v commands=%v", err, sh.commands)
	}
}

func TestEnsureAdminNetworkPriorityReconnectsAfterFailure(t *testing.T) {
	sh := &gatewayPriorityShell{failPriority: true}
	manager := NewManager(sh, environment.NewFakeEnvStorage()).(*DefaultManager)
	if err := manager.ensureAdminNetworkPriority(); err == nil || !strings.Contains(err.Error(), "Docker 28") {
		t.Fatalf("expected actionable gateway-priority error, got %v", err)
	}
	if len(sh.commands) != 3 || strings.Contains(sh.commands[2], "--gw-priority") ||
		!strings.Contains(sh.commands[2], "--ip 172.19.0.2 --alias kool-proxy-admin kool_proxy_admin kool-proxy") {
		t.Fatalf("failed priority upgrade must reconnect the original network: %v", sh.commands)
	}
}

func TestProxyStartupDoesNotResumeUntrustedAutosave(t *testing.T) {
	if strings.Contains(caddyStartCmd, "--resume") || strings.Contains(caddyStartCmd, "autosave") {
		t.Fatalf("proxy startup must not resume an unvalidated autosave: %s", caddyStartCmd)
	}
}

func TestProxyCompatibilityRequiresSecureStoredCommand(t *testing.T) {
	expectedCommand := `["/bin/sh"]|["-c","` + strings.ReplaceAll(caddyStartCmd, `"`, `\"`) + `"]`
	secure := `{"kool_proxy_admin":{}}|` + expectedCommand
	legacy := `{"kool_proxy_admin":{}}|["/bin/sh"]|["-c","caddy run --resume"]`
	if !strings.HasSuffix(secure, expectedCommand) {
		t.Fatal("expected secure stored command to be accepted")
	}
	if strings.HasSuffix(legacy, expectedCommand) {
		t.Fatal("expected legacy resume command to require container recreation")
	}
}

func TestParseExistingProxyPortsAndNetworks(t *testing.T) {
	bindings := parsePortBindings(`{"80/tcp":[{"HostIp":"127.0.0.1","HostPort":"8080"}],"3001/tcp":[{"HostIp":"0.0.0.0","HostPort":"3001"}],"443/tcp":[{"HostIp":"::1","HostPort":"8443"}]}`)
	if strings.Join(bindings[80], ",") != "127.0.0.1:8080:80" || strings.Join(bindings[3001], ",") != "0.0.0.0:3001:3001" || strings.Join(bindings[443], ",") != "[::1]:8443:443" {
		t.Fatalf("expected exact existing proxy bindings to be preserved, got %v", bindings)
	}
	networks := parseDockerObjectKeys(`{"project_b":{},"kool_proxy_admin":{},"project_a":{}}`)
	expected := []string{"kool_proxy_admin", "project_a", "project_b"}
	if strings.Join(networks, ",") != strings.Join(expected, ",") {
		t.Fatalf("expected sorted existing networks %v, got %v", expected, networks)
	}
}

func TestCopyPortSetPreservesOriginalExpansionPorts(t *testing.T) {
	original := map[int][]string{80: {"127.0.0.1:8080:80"}}
	expanded := copyPortBindings(original)
	expanded[3001] = []string{"3001:3001"}
	if strings.Join(original[80], ",") != "127.0.0.1:8080:80" || original[3001] != nil || expanded[3001] == nil {
		t.Fatalf("expected rollback ports to remain independent, original=%v expanded=%v", original, expanded)
	}
}

func TestAdminBindingIsExcludedFromRecreatedListenerBindings(t *testing.T) {
	bindings := parsePortBindings(`{"2019/tcp":[{"HostIp":"0.0.0.0","HostPort":"2019"}],"80/tcp":[{"HostIp":"0.0.0.0","HostPort":"80"}]}`)
	replacement := copyPortBindings(bindings)
	delete(replacement, 2019)
	if bindings[2019] == nil || replacement[2019] != nil || replacement[80] == nil {
		t.Fatalf("expected admin binding excluded only from replacement, original=%v replacement=%v", bindings, replacement)
	}
}

func TestRestoreAppsIfUnchangedPreservesConcurrentUpdate(t *testing.T) {
	current := []byte(`{"http":{"servers":{"current":{}}}}`)
	restored := false
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Method == http.MethodGet {
			_, _ = response.Write(current)
			return
		}
		restored = true
	}))
	defer server.Close()

	manager := NewManager(&shell.FakeShell{}, environment.NewFakeEnvStorage()).(*DefaultManager)
	manager.adminURL = server.URL
	committed := []byte(`{"http":{"servers":{"committed":{}}}}`)
	if err := manager.restoreAppsIfUnchanged(committed, true, []byte(`{}`), true); err != nil {
		t.Fatal(err)
	}
	if restored {
		t.Fatal("did not expect rollback to overwrite concurrent Caddy changes")
	}
}

func TestRemoveServiceRoutesSupportsLegacyAliases(t *testing.T) {
	for _, legacy := range []bool{false, true} {
		t.Run(fmt.Sprintf("legacy=%v", legacy), func(t *testing.T) {
			state, server := newCaddyRouteState(t)
			manager := testRouteManager(server.URL, "example", "app.localhost")
			app := route{Service: "app", Listen: 80, Target: 8080, Hosts: []string{"@"}}
			node := route{Service: "node", Listen: 3001, Target: 3001, Hosts: []string{"@"}}
			mustRegister(t, manager, app)
			mustRegister(t, manager, node)
			other := testRouteManager(server.URL, "other", "other.localhost")
			mustRegister(t, other, app)
			if legacy {
				for index, raw := range state.routes["kool-80"] {
					state.routes["kool-80"][index] = json.RawMessage(strings.ReplaceAll(string(raw), manager.alias("app")+":8080", "example-app:8080"))
				}
			}
			if err := manager.removeProjectRoutes([]string{"app"}); err != nil {
				t.Fatal(err)
			}
			state.requireRoutes(t, "kool-80", []string{other.routeID(app)})
			state.requireRoutes(t, "kool-3001", []string{manager.routeID(node)})
		})
	}
}

func TestWorkspaceRoutePrecedence(t *testing.T) {
	proxyRoute := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@", "*"}}
	viteRoute := route{Service: "node", Listen: 3001, Target: 3001, Hosts: []string{"@", "*"}}

	t.Run("source started before workspace", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		workspace := testRouteManager(server.URL, "exlink-workspace-task-a", "task-a.workspace.exlink.localhost")

		mustRegister(t, source, proxyRoute)
		mustRegister(t, workspace, proxyRoute)

		state.requireRoutes(t, "kool-80", []string{
			"kool-exlink-workspace-task-a-app-80-80",
			"kool-exlink-app-80-80",
		})
		state.requireUpstream(t, "kool-80", "kool-exlink-workspace-task-a-app-80-80", "kool-dc6777eafc0a9c53:80")
	})

	t.Run("workspace started before and routes re-registered", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		workspace := testRouteManager(server.URL, "exlink-workspace-task-a", "task-a.workspace.exlink.localhost")

		mustRegister(t, workspace, proxyRoute)
		mustRegister(t, source, proxyRoute)
		mustRegister(t, source, proxyRoute)
		mustRegister(t, workspace, proxyRoute)

		state.requireRoutes(t, "kool-80", []string{
			"kool-exlink-workspace-task-a-app-80-80",
			"kool-exlink-app-80-80",
		})
	})

	t.Run("multiple workspaces and unrelated project retain order", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		other := testRouteManager(server.URL, "exlink-api", "other.localhost")
		workspaceA := testRouteManager(server.URL, "exlink-workspace-task-a", "task-a.workspace.exlink.localhost")
		workspaceB := testRouteManager(server.URL, "exlink-workspace-task-b", "task-b.workspace.exlink.localhost")

		mustRegister(t, source, proxyRoute)
		mustRegister(t, other, proxyRoute)
		mustRegister(t, workspaceA, proxyRoute)
		mustRegister(t, workspaceB, proxyRoute)
		mustRegister(t, workspaceA, proxyRoute)

		state.requireRoutes(t, "kool-80", []string{
			"kool-exlink-workspace-task-a-app-80-80",
			"kool-exlink-workspace-task-b-app-80-80",
			"kool-exlink-app-80-80",
			"kool-exlink-api-app-80-80",
		})
	})

	t.Run("app and Vite listeners use the same precedence", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		workspace := testRouteManager(server.URL, "exlink-workspace-task-a", "task-a.workspace.exlink.localhost")

		for _, manager := range []*DefaultManager{source, workspace} {
			mustRegister(t, manager, proxyRoute)
			mustRegister(t, manager, viteRoute)
		}

		state.requireRoutes(t, "kool-80", []string{
			"kool-exlink-workspace-task-a-app-80-80",
			"kool-exlink-app-80-80",
		})
		state.requireRoutes(t, "kool-3001", []string{
			"kool-exlink-workspace-task-a-node-3001-3001",
			"kool-exlink-node-3001-3001",
		})
	})

	t.Run("stopping one workspace removes only its routes", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		workspaceA := testRouteManager(server.URL, "exlink-workspace-task-a", "task-a.workspace.exlink.localhost")
		workspaceB := testRouteManager(server.URL, "exlink-workspace-task-b", "task-b.workspace.exlink.localhost")

		for _, manager := range []*DefaultManager{source, workspaceA, workspaceB} {
			mustRegister(t, manager, proxyRoute)
			mustRegister(t, manager, viteRoute)
		}
		if err := workspaceA.removeProjectRoutes(nil); err != nil {
			t.Fatal(err)
		}

		state.requireRoutes(t, "kool-80", []string{
			"kool-exlink-workspace-task-b-app-80-80",
			"kool-exlink-app-80-80",
		})
		state.requireRoutes(t, "kool-3001", []string{
			"kool-exlink-workspace-task-b-node-3001-3001",
			"kool-exlink-node-3001-3001",
		})
		if err := source.removeProjectRoutes(nil); err != nil {
			t.Fatal(err)
		}
		state.requireRoutes(t, "kool-80", []string{"kool-exlink-workspace-task-b-app-80-80"})
		state.requireRoutes(t, "kool-3001", []string{"kool-exlink-workspace-task-b-node-3001-3001"})
	})

	t.Run("changed configuration removes stale routes on every listener", func(t *testing.T) {
		state, server := newCaddyRouteState(t)
		source := testRouteManager(server.URL, "exlink", "exlink.localhost")
		oldApp := route{Service: "app", Listen: 80, Target: 80, Hosts: []string{"@", "*"}}
		oldVite := route{Service: "node", Listen: 3001, Target: 3001, Hosts: []string{"@", "*"}}
		newApp := route{Service: "app", Listen: 8080, Target: 8080, Hosts: []string{"@", "*"}}

		mustRegister(t, source, oldApp)
		mustRegister(t, source, oldVite)
		if err := source.reconcileRoutes([]route{newApp}); err != nil {
			t.Fatal(err)
		}

		state.requireRoutes(t, "kool-80", nil)
		state.requireRoutes(t, "kool-3001", nil)
	})
}

type caddyRouteState struct {
	routes map[string][]json.RawMessage
}

func newCaddyRouteState(t *testing.T) (*caddyRouteState, *httptest.Server) {
	t.Helper()
	state := &caddyRouteState{routes: make(map[string][]json.RawMessage)}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		const serverPrefix = "/config/apps/http/servers/"
		if request.URL.Path == "/config/apps" {
			switch request.Method {
			case http.MethodGet:
				servers := make(map[string]map[string][]json.RawMessage, len(state.routes))
				for serverID, routes := range state.routes {
					servers[serverID] = map[string][]json.RawMessage{"routes": routes}
				}
				_ = json.NewEncoder(response).Encode(map[string]interface{}{"http": map[string]interface{}{"servers": servers}, "tls": map[string]interface{}{"automation": map[string]interface{}{"policies": []interface{}{}}}})
			case http.MethodPatch:
				var apps map[string]interface{}
				if err := json.NewDecoder(request.Body).Decode(&apps); err != nil {
					http.Error(response, err.Error(), http.StatusBadRequest)
					return
				}
				servers := caddyServers(apps)
				state.routes = make(map[string][]json.RawMessage, len(servers))
				for serverID, server := range servers {
					for _, route := range caddyRoutes(server) {
						raw, _ := json.Marshal(route)
						state.routes[serverID] = append(state.routes[serverID], raw)
					}
				}
			}
			return
		}
		if request.Method == http.MethodGet && request.URL.Path == strings.TrimSuffix(serverPrefix, "/") {
			servers := make(map[string]map[string][]json.RawMessage, len(state.routes))
			for serverID, routes := range state.routes {
				servers[serverID] = map[string][]json.RawMessage{"routes": routes}
			}
			_ = json.NewEncoder(response).Encode(servers)
			return
		}
		switch {
		case request.Method == http.MethodDelete && strings.HasPrefix(request.URL.Path, "/id/"):
			id := strings.TrimPrefix(request.URL.Path, "/id/")
			for serverID, routes := range state.routes {
				for index, route := range routes {
					if caddyRouteID(route) == id {
						state.routes[serverID] = append(routes[:index], routes[index+1:]...)
						response.WriteHeader(http.StatusOK)
						return
					}
				}
			}
			response.WriteHeader(http.StatusNotFound)
			return
		case !strings.HasPrefix(request.URL.Path, serverPrefix):
			response.WriteHeader(http.StatusOK)
			return
		}

		path := strings.TrimPrefix(request.URL.Path, serverPrefix)
		parts := strings.Split(path, "/")
		serverID := parts[0]
		isRoutes := len(parts) == 2 && parts[1] == "routes"
		switch {
		case request.Method == http.MethodGet && isRoutes:
			routes, exists := state.routes[serverID]
			if !exists {
				response.WriteHeader(http.StatusNotFound)
				return
			}
			_ = json.NewEncoder(response).Encode(routes)
		case request.Method == http.MethodGet:
			routes, exists := state.routes[serverID]
			if !exists {
				_, _ = response.Write([]byte("null"))
				return
			}
			_ = json.NewEncoder(response).Encode(map[string]interface{}{"routes": routes})
		case request.Method == http.MethodPost && len(parts) == 1:
			var server struct {
				Routes []json.RawMessage `json:"routes"`
			}
			if err := json.NewDecoder(request.Body).Decode(&server); err != nil {
				http.Error(response, err.Error(), http.StatusBadRequest)
				return
			}
			if server.Routes == nil {
				server.Routes = []json.RawMessage{}
			}
			state.routes[serverID] = server.Routes
		case request.Method == http.MethodPatch && isRoutes:
			var routes []json.RawMessage
			if err := json.NewDecoder(request.Body).Decode(&routes); err != nil {
				http.Error(response, err.Error(), http.StatusBadRequest)
				return
			}
			state.routes[serverID] = routes
		default:
			response.WriteHeader(http.StatusOK)
		}
	}))
	t.Cleanup(server.Close)
	return state, server
}

func testRouteManager(adminURL, project, host string) *DefaultManager {
	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_PROXY_HOST", host)
	env.Set("COMPOSE_PROJECT_NAME", project)
	manager := NewManager(&shell.FakeShell{}, env).(*DefaultManager)
	manager.adminURL = adminURL
	return manager
}

func mustRegister(t *testing.T, manager *DefaultManager, route route) {
	t.Helper()
	if err := manager.register(route); err != nil {
		t.Fatal(err)
	}
}

func (state *caddyRouteState) requireRoutes(t *testing.T, serverID string, expected []string) {
	t.Helper()
	var actual []string
	for _, route := range state.routes[serverID] {
		actual = append(actual, caddyRouteID(route))
	}
	if strings.Join(actual, ",") != strings.Join(expected, ",") {
		t.Fatalf("expected %s routes %v, got %v", serverID, expected, actual)
	}
}

func (state *caddyRouteState) requireUpstream(t *testing.T, serverID, routeID, expected string) {
	t.Helper()
	for _, rawRoute := range state.routes[serverID] {
		if caddyRouteID(rawRoute) != routeID {
			continue
		}
		var routeConfig struct {
			Handle []struct {
				Upstreams []struct {
					Dial string `json:"dial"`
				} `json:"upstreams"`
			} `json:"handle"`
		}
		if json.Unmarshal(rawRoute, &routeConfig) != nil || len(routeConfig.Handle) == 0 || len(routeConfig.Handle[0].Upstreams) == 0 {
			t.Fatalf("route %s has no upstream", routeID)
		}
		if actual := routeConfig.Handle[0].Upstreams[0].Dial; actual != expected {
			t.Fatalf("expected route %s upstream %s, got %s", routeID, expected, actual)
		}
		return
	}
	t.Fatalf("route %s was not found", routeID)
}

func caddyRouteID(route json.RawMessage) string {
	var metadata caddyRouteMetadata
	_ = json.Unmarshal(route, &metadata)
	return metadata.ID
}
