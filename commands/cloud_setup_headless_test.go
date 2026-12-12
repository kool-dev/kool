package commands

import (
	"encoding/json"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/setup"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const headlessCompose = `services:
  app:
    build: .
    ports:
      - "8080:80"
      - "127.0.0.1:9000:9000/tcp"
  cache:
    image: redis:7
    ports:
      - "6379"
  static:
    image: nginx:alpine
    volumes:
      - ./public:/usr/share/nginx/html
      - logs:/var/log/nginx
  tooling:
    command: ["true"]
`

// newHeadlessSetup is a kool cloud setup without a terminal, in a project
// with the given docker-compose.yml (and a Dockerfile for build: .)
func newHeadlessSetup(t *testing.T, composeYml string, args ...string) (s *KoolCloudSetup, dir string, err error) {
	t.Helper()
	t.Setenv("COMPOSE_FILE", "")

	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(composeYml), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)

	rules := &fakeAgentRules{}
	prompts := &shell.FakePromptSelect{}
	s = &KoolCloudSetup{
		*(newDefaultKoolService().Fake()),
		setup.NewDefaultCloudSetupParser(dir),
		prompts,
		env,
		false,
		rules.write,
		&KoolCloudSetupFlags{},
	}
	s.shell.(*shell.FakeShell).MockIsTerminal = false

	cmd := NewSetupCommand(s)
	cmd.SetArgs(args)
	err = cmd.Execute()

	if prompts.CalledAsk || len(prompts.CalledConfirm) > 0 {
		t.Errorf("setup asked a question without a terminal")
	}
	return
}

func readCloudYml(t *testing.T, dir string) string {
	t.Helper()
	content, err := os.ReadFile(filepath.Join(dir, "kool.cloud.yml"))
	if err != nil {
		t.Fatalf("kool.cloud.yml not written: %v", err)
	}
	return string(content)
}

func TestCloudSetupWithoutTerminalTakesDefaults(t *testing.T) {
	s, dir, err := newHeadlessSetup(t, headlessCompose)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	config := readCloudYml(t, dir)
	for _, want := range []string{"app:", "expose: 80", "public: true", "cache:", "expose: 6379", "static:"} {
		if !strings.Contains(config, want) {
			t.Errorf("expected %q in kool.cloud.yml:\n%s", want, config)
		}
	}
	if strings.Contains(config, "tooling") {
		t.Errorf("a service with no image or build must be skipped:\n%s", config)
	}
	if strings.Count(config, "public: true") != 1 {
		t.Errorf("expected exactly one public service:\n%s", config)
	}

	// no Dockerfile is written without --create-dockerfile: the existing one stays
	if content, _ := os.ReadFile(filepath.Join(dir, "Dockerfile")); string(content) != "FROM scratch\n" {
		t.Errorf("the Dockerfile must be left alone, got %q", content)
	}

	out := strings.Join(s.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "Configuration file: ") {
		t.Errorf("expected the setup summary, got:\n%s", out)
	}
}

func TestCloudSetupFlags(t *testing.T) {
	_, dir, err := newHeadlessSetup(t, headlessCompose, "--service", "app,cache", "--public", "cache", "--port", "app=9000")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	config := readCloudYml(t, dir)
	if strings.Contains(config, "static") {
		t.Errorf("only the --service ones must deploy:\n%s", config)
	}
	if !strings.Contains(config, "expose: 9000") {
		t.Errorf("expected --port app=9000:\n%s", config)
	}
	// cache is public, app is not
	cacheAt, appAt := strings.Index(config, "cache:"), strings.Index(config, "app:")
	publicAt := strings.Index(config, "public: true")
	if publicAt < cacheAt || (appAt > cacheAt && publicAt > appAt) || strings.Count(config, "public: true") != 1 {
		t.Errorf("expected cache to be the one public service:\n%s", config)
	}
}

func TestCloudSetupFlagErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"unknown service":       {[]string{"--service", "web"}, `--service web: docker-compose.yml has no service "web" (services: app, cache, static, tooling)`},
		"unknown public":        {[]string{"--public", "web"}, `--public web: docker-compose.yml has no service "web"`},
		"public not deployed":   {[]string{"--service", "app", "--public", "cache"}, "add --service cache"},
		"public without image":  {[]string{"--public", "tooling"}, "--public tooling: service 'tooling' is not deployed"},
		"public maps no port":   {[]string{"--public", "static"}, "--port static=<port>"},
		"unknown port service":  {[]string{"--port", "web=80"}, `--port web=80: docker-compose.yml has no service "web"`},
		"bad port":              {[]string{"--port", "app=http"}, "--port app=http: the port must be a number from 1 to 65535"},
		"service without image": {[]string{"--service", "tooling"}, "unable to deploy service 'tooling'"},
	} {
		t.Run(name, func(t *testing.T) {
			_, dir, err := newHeadlessSetup(t, headlessCompose, tc.args...)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("expected an error with %q, got %v", tc.want, err)
			}
			if _, statErr := os.Stat(filepath.Join(dir, "kool.cloud.yml")); statErr == nil {
				t.Error("kool.cloud.yml written although setup failed")
			}
		})
	}
}

func TestCloudSetupPublicPortFlag(t *testing.T) {
	// --port gives a port to a service that maps none, so it can be public
	_, dir, err := newHeadlessSetup(t, headlessCompose, "--service", "static", "--public", "static", "--port", "static=80")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if config := readCloudYml(t, dir); !strings.Contains(config, "expose: 80") || !strings.Contains(config, "public: true") {
		t.Errorf("expected static public on port 80:\n%s", config)
	}
}

func TestCloudSetupCreateDockerfile(t *testing.T) {
	compose := "services:\n  web:\n    image: nginx:alpine\n    ports: [\"80\"]\n    volumes:\n      - ./public:/usr/share/nginx/html\n      - logs:/var/log\n"
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(compose), 0o644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), &shell.FakePromptSelect{}, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = false

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{"--create-dockerfile"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	dockerfile, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	if err != nil {
		t.Fatalf("expected a Dockerfile: %v", err)
	}
	if string(dockerfile) != "FROM nginx:alpine\n\nCOPY ./public /usr/share/nginx/html\n" {
		t.Errorf("unexpected Dockerfile:\n%s", dockerfile)
	}
	if config := readCloudYml(t, dir); !strings.Contains(config, "build: .") {
		t.Errorf("expected the service to build the new Dockerfile:\n%s", config)
	}
}

func TestCloudSetupDryRun(t *testing.T) {
	s, dir, err := newHeadlessSetup(t, headlessCompose, "--dry-run", "--create-dockerfile")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "kool.cloud.yml")); statErr == nil {
		t.Error("--dry-run must not write kool.cloud.yml")
	}
	if content, _ := os.ReadFile(filepath.Join(dir, "Dockerfile")); string(content) != "FROM scratch\n" {
		t.Errorf("--dry-run must not write a Dockerfile, got %q", content)
	}
	if rules := s.agentRules; rules == nil {
		t.Fatal("expected a rules writer")
	}
	out := strings.Join(s.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "services:") || !strings.Contains(out, "public: true") {
		t.Errorf("expected the config printed, got:\n%s", out)
	}
}

func TestCloudSetupJSON(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(headlessCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	prompts := &shell.FakePromptSelect{}
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), prompts, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	// a terminal, but JSON output: no questions
	s.shell.(*shell.FakeShell).MockIsTerminal = true
	s.shell.(*shell.FakeShell).MockIsJSONOutput = true

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if prompts.CalledAsk || len(prompts.CalledConfirm) > 0 {
		t.Error("setup asked a question in JSON output mode")
	}

	lines := s.shell.(*shell.FakeShell).OutLines
	if len(lines) != 1 {
		t.Fatalf("expected one JSON line on stdout, got %q", lines)
	}
	var result setupResultJSON
	if err := json.Unmarshal([]byte(lines[0]), &result); err != nil {
		t.Fatalf("invalid JSON %q: %v", lines[0], err)
	}
	if result.Status != "created" || result.Public != "app" || strings.Join(result.Services, ",") != "app,cache,static" ||
		result.ConfigFile != filepath.Join(dir, "kool.cloud.yml") || len(result.Notes) != 1 {
		t.Errorf("unexpected result: %+v", result)
	}
}

func TestCloudSetupWithoutCompose(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), &shell.FakePromptSelect{}, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = false

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{"--yes"})
	err := cmd.Execute()
	if err == nil || !strings.Contains(err.Error(), "docker-compose.yml") || !strings.Contains(err.Error(), "by hand") {
		t.Errorf("expected the no-compose error pointing at writing the files by hand, got %v", err)
	}
}

func TestCloudSetupYesInTerminalDoesNotAsk(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(headlessCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	prompts := &shell.FakePromptSelect{}
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), prompts, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = true

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{"-y"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if prompts.CalledAsk || len(prompts.CalledConfirm) > 0 {
		t.Error("--yes must not ask")
	}
	readCloudYml(t, dir)
}

func TestCloudSetupInteractiveStillAsks(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(headlessCompose), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "Dockerfile"), []byte("FROM scratch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	prompts := &shell.FakePromptSelect{
		MockConfirm: map[string]bool{
			"Do you want to deploy the service container '%s'?":     true,
			"Do you want to make service '%s' publicly accessible?": true,
		},
		MockAnswer: map[string]string{"Which port do you want to use for this service?": "9000"},
	}
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), prompts, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = true

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{"--service", "app,cache,static"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	// --service answered which to deploy; the rest was asked
	var asked []string
	for _, c := range prompts.CalledConfirm {
		asked = append(asked, fmt.Sprintf("%v", *c))
	}
	joined := strings.Join(asked, "\n")
	if strings.Contains(joined, "deploy the service container") {
		t.Errorf("--service must answer the deploy question, asked:\n%s", joined)
	}
	if !strings.Contains(joined, "publicly accessible") || !strings.Contains(joined, "create a new Dockerfile") {
		t.Errorf("expected the other questions asked in a terminal, asked:\n%s", joined)
	}
	if !prompts.CalledAsk {
		t.Error("expected the port question for app's two ports")
	}
	if config := readCloudYml(t, dir); !strings.Contains(config, "expose: 9000") {
		t.Errorf("expected the asked port:\n%s", config)
	}
}

func TestContainerPort(t *testing.T) {
	for mapping, want := range map[string]string{"80": "80", "8080:80": "80", "127.0.0.1:8080:80/tcp": "80", "3000/udp": "3000", "${PORT:-80}:80": "80"} {
		if got := containerPort(mapping); got != want {
			t.Errorf("containerPort(%q) = %q, want %q", mapping, got, want)
		}
	}
}
