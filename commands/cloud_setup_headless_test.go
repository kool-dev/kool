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
	if !strings.Contains(config, "tooling:\n        deploy: false\n") {
		t.Errorf("a service with no image or build must be skipped, with deploy: false:\n%s", config)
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
	// Kool.dev Cloud deploys every docker-compose service without deploy: false
	for _, name := range []string{"static", "tooling"} {
		if !strings.Contains(config, name+":\n        deploy: false\n") {
			t.Errorf("only the --service ones must deploy: %s needs deploy: false:\n%s", name, config)
		}
	}
	if strings.Count(config, "deploy: false") != 2 {
		t.Errorf("app and cache are deployed:\n%s", config)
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
		result.ConfigFile != filepath.Join(dir, "kool.cloud.yml") || len(result.Notes) != 2 || strings.Join(result.NotDeployed, ",") != "tooling" {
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
	if !strings.Contains(joined, "publicly accessible") {
		t.Errorf("expected the other questions asked in a terminal, asked:\n%s", joined)
	}
	// the project already has a Dockerfile (app builds it): no other is offered
	if strings.Contains(joined, "create a new Dockerfile") {
		t.Errorf("a Dockerfile can't be written over the project's, asked:\n%s", joined)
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

const multiServiceCompose = `services:
  app:
    image: kooldev/php:8.4-nginx
    ports: ["80:80"]
    volumes:
      - .:/app:delegated
  worker:
    image: kooldev/php:8.4
    volumes:
      - .:/app
  database:
    image: mysql/mysql-server:8.0
    volumes:
      - ./docker/mysql:/docker-entrypoint-initdb.d
      - database:/var/lib/mysql
  cache:
    image: redis:7-alpine
    volumes:
      - cache:/data
`

// newSetupIn runs kool cloud setup without a terminal in a project with the
// given docker-compose.yml and no Dockerfile
func newSetupIn(t *testing.T, composeYml string, jsonOutput bool, args ...string) (s *KoolCloudSetup, dir string, err error) {
	t.Helper()
	t.Setenv("COMPOSE_FILE", "")

	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(composeYml), 0o644); err != nil {
		t.Fatal(err)
	}

	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	s = &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), &shell.FakePromptSelect{}, env, false, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = false
	s.shell.(*shell.FakeShell).MockIsJSONOutput = jsonOutput

	cmd := NewSetupCommand(s)
	cmd.SetArgs(args)
	err = cmd.Execute()
	return
}

func TestCloudSetupCreateDockerfileOnlyForTheAppService(t *testing.T) {
	s, dir, err := newSetupIn(t, multiServiceCompose, true, "--create-dockerfile")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var result setupResultJSON
	assertOneJSONObject(t, s.shell.(*shell.FakeShell).OutLines, &result)

	dockerfile, err := os.ReadFile(filepath.Join(dir, "Dockerfile"))
	if err != nil {
		t.Fatalf("expected the app's Dockerfile: %v", err)
	}
	if string(dockerfile) != "FROM kooldev/php:8.4-nginx\n\nCOPY . /app\n" {
		t.Errorf("the Dockerfile must be the app's:\n%s", dockerfile)
	}

	config := readCloudYml(t, dir)
	if strings.Count(config, "build: .") != 1 || !strings.Contains(config, "app:\n        build: .\n") {
		t.Errorf("only app builds the Dockerfile written for it:\n%s", config)
	}
	if len(result.Dockerfiles) != 1 {
		t.Errorf("expected one Dockerfile in the result: %+v", result)
	}

	notes := strings.Join(result.Notes, "\n")
	for _, want := range []string{
		"Service 'worker' runs image 'kooldev/php:8.4' on the project's files, and the Dockerfile kool wrote builds 'app'. If it runs the same code, set imageFrom: app",
		"Service 'database' runs image 'mysql/mysql-server:8.0' with bind-mounted folders, and the Dockerfile kool wrote builds 'app'",
		"Service 'database' (mysql/mysql-server:8.0) deploys as a container without a disk",
		"Service 'cache' (redis:7-alpine) deploys as a container without a disk",
	} {
		if !strings.Contains(notes, want) {
			t.Errorf("expected the note %q in:\n%s", want, notes)
		}
	}

	// the named volumes were reported on stderr, not on stdout
	info := strings.Join(s.shell.(*shell.FakeShell).InfoLines, "\n")
	if !strings.Contains(info, "Skipping named volume") && !strings.Contains(info, "Going to create Dockerfile for service 'app'") {
		t.Errorf("expected the progress on stderr, got:\n%s", info)
	}
}

func TestCloudSetupCreateDockerfileWithoutAnAppService(t *testing.T) {
	compose := "services:\n  web:\n    image: nginx\n    ports: [\"80\"]\n    volumes: [\"./public:/usr/share/nginx/html\"]\n  docs:\n    image: nginx\n    ports: [\"8080:80\"]\n    volumes: [\"./docs:/usr/share/nginx/html\"]\n"

	_, dir, err := newSetupIn(t, compose, false, "--create-dockerfile")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, statErr := os.Stat(filepath.Join(dir, "Dockerfile")); statErr == nil {
		t.Error("two candidates and no app or --public: no Dockerfile may be written")
	}
	if config := readCloudYml(t, dir); strings.Contains(config, "build:") {
		t.Errorf("no service may build a Dockerfile that wasn't written for it:\n%s", config)
	}

	// --public picks the service it is written for
	_, dir, err = newSetupIn(t, compose, false, "--create-dockerfile", "--public", "web")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if dockerfile, _ := os.ReadFile(filepath.Join(dir, "Dockerfile")); string(dockerfile) != "FROM nginx\n\nCOPY ./public /usr/share/nginx/html\n" {
		t.Errorf("expected the Dockerfile of web:\n%s", dockerfile)
	}
	if config := readCloudYml(t, dir); strings.Count(config, "build: .") != 1 || !strings.Contains(config, "web:\n        build: .\n") {
		t.Errorf("only web builds:\n%s", config)
	}
}

func TestCloudSetupServiceFlagSetsDeployFalse(t *testing.T) {
	s, dir, err := newSetupIn(t, multiServiceCompose, true, "--service", "app")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var result setupResultJSON
	assertOneJSONObject(t, s.shell.(*shell.FakeShell).OutLines, &result)

	config := readCloudYml(t, dir)
	for _, name := range []string{"cache", "database", "worker"} {
		if !strings.Contains(config, "    "+name+":\n        deploy: false\n") {
			t.Errorf("%s is not selected: it needs deploy: false, or Kool.dev Cloud deploys it:\n%s", name, config)
		}
	}
	if strings.Contains(config, "app:\n        deploy:") {
		t.Errorf("app is deployed:\n%s", config)
	}
	if strings.Join(result.Services, ",") != "app" || strings.Join(result.NotDeployed, ",") != "cache,database,worker" {
		t.Errorf("unexpected result: %+v", result)
	}

	notes := strings.Join(result.Notes, "\n")
	if !strings.Contains(notes, "Service 'database' (mysql/mysql-server:8.0) is not deployed (deploy: false): point the app at another database") {
		t.Errorf("expected a note on the database that is not deployed:\n%s", notes)
	}
}

func TestCloudSetupJSONStdoutIsOneObject(t *testing.T) {
	for name, args := range map[string][]string{
		"defaults":          {},
		"dry run":           {"--dry-run"},
		"create dockerfile": {"--create-dockerfile", "--dry-run"},
		"flags":             {"--service", "app,cache", "--public", "app", "--port", "app=80"},
	} {
		t.Run(name, func(t *testing.T) {
			s, _, err := newSetupIn(t, multiServiceCompose, true, args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			var out setupResultJSON
			assertOneJSONObject(t, s.shell.(*shell.FakeShell).OutLines, &out)
			for _, note := range out.Notes {
				if strings.HasPrefix(note, "⇒") || note != strings.TrimSpace(note) {
					t.Errorf("JSON notes are plain text, got %q", note)
				}
			}
		})
	}
}

func TestCloudSetupCreateDockerfileForASelectedService(t *testing.T) {
	// app mounts the project but is left out: the Dockerfile is web's
	compose := `services:
  app:
    image: kooldev/php:8.4
    volumes: [".:/app"]
  web:
    image: kooldev/node:20
    ports: ["80:3000"]
    volumes: ["./public:/app/public"]
`
	s, dir, err := newSetupIn(t, compose, true, "--service", "web", "--create-dockerfile")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var result setupResultJSON
	assertOneJSONObject(t, s.shell.(*shell.FakeShell).OutLines, &result)
	if len(result.Dockerfiles) != 1 {
		t.Errorf("expected the Dockerfile of web, got %v", result.Dockerfiles)
	}
	if dockerfile, err := os.ReadFile(filepath.Join(dir, "Dockerfile")); err != nil || !strings.HasPrefix(string(dockerfile), "FROM kooldev/node:20") {
		t.Errorf("expected web's Dockerfile: %v\n%s", err, dockerfile)
	}
	if config := readCloudYml(t, dir); !strings.Contains(config, "web:\n        build: .\n") || !strings.Contains(config, "app:\n        deploy: false\n") {
		t.Errorf("web builds it, app is not deployed:\n%s", config)
	}
}

func TestCloudSetupWritesNothingWhenAFlagFails(t *testing.T) {
	compose := `services:
  app:
    image: kooldev/php:8.4
    ports: ["80:80"]
    volumes: [".:/app"]
  web:
    image: nginx
`
	_, dir, err := newSetupIn(t, compose, true, "--create-dockerfile", "--public", "web")
	if err == nil || !strings.Contains(err.Error(), "--public web") {
		t.Fatalf("expected the --public error, got %v", err)
	}

	for _, name := range []string{"Dockerfile", "kool.cloud.yml"} {
		if _, statErr := os.Lstat(filepath.Join(dir, name)); statErr == nil {
			t.Errorf("%s was written before the flags were checked", name)
		}
	}
}

// runSetupIn runs kool cloud setup --json without a terminal in dir, with
// the given docker-compose.yml
func runSetupIn(t *testing.T, dir, composeYml string, args ...string) error {
	t.Helper()
	t.Setenv("COMPOSE_FILE", "")
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(composeYml), 0o644); err != nil {
		t.Fatal(err)
	}

	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), &shell.FakePromptSelect{}, env, false, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsJSONOutput = true

	cmd := NewSetupCommand(s)
	cmd.SetArgs(args)
	return cmd.Execute()
}

func TestCloudSetupNeverWritesThroughASymlink(t *testing.T) {
	compose := `services:
  app:
    image: kooldev/php:8.4
    ports: ["80:80"]
    volumes: [".:/app"]
`
	outside := filepath.Join(t.TempDir(), "outside")

	t.Run("a broken Dockerfile link is the project's", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, "Dockerfile")); err != nil {
			t.Skip("no symlinks here:", err)
		}

		if err := runSetupIn(t, dir, compose, "--create-dockerfile"); err != nil {
			t.Fatal(err)
		}

		if _, err := os.Lstat(outside); err == nil {
			t.Error("the Dockerfile link was written through")
		}
		if config := readCloudYml(t, dir); strings.Contains(config, "build: .") {
			t.Errorf("no build for a Dockerfile kool didn't write:\n%s", config)
		}
	})

	t.Run("a broken kool.cloud.yml link is a config kool keeps", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.Symlink(outside, filepath.Join(dir, "kool.cloud.yml")); err != nil {
			t.Skip("no symlinks here:", err)
		}

		_ = runSetupIn(t, dir, compose)

		if _, err := os.Lstat(outside); err == nil {
			t.Error("kool.cloud.yml link was written through")
		}
	})

	t.Run("writeNewFile refuses an existing name", func(t *testing.T) {
		link := filepath.Join(t.TempDir(), "link")
		if err := os.Symlink(outside, link); err != nil {
			t.Skip("no symlinks here:", err)
		}
		if err := writeNewFile(link, []byte("x")); err == nil || !strings.Contains(err.Error(), "already exists") {
			t.Errorf("expected a refusal, got %v", err)
		}
		if _, err := os.Lstat(outside); err == nil {
			t.Error("written through the link")
		}
	})
}
