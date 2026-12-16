package commands

import (
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/setup"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	yaml3 "gopkg.in/yaml.v3"
)

// parsedCloudYml is the kool.cloud.yml setup wrote in dir
func parsedCloudYml(t *testing.T, dir string) map[string]map[string]interface{} {
	t.Helper()
	var doc struct {
		Services map[string]map[string]interface{} `yaml:"services"`
	}
	if err := yaml3.Unmarshal([]byte(readCloudYml(t, dir)), &doc); err != nil {
		t.Fatalf("kool.cloud.yml does not parse: %v", err)
	}
	return doc.Services
}

// kool cloud deploy builds only what kool.cloud.yml says, so setup must
// carry each deployed service's build, or its image, over from
// docker-compose.yml
func TestCloudSetupKeepsTheComposeBuildOrImage(t *testing.T) {
	cases := []struct {
		name      string
		compose   string
		args      []string
		wantBuild interface{}
		wantImage interface{}
		wantNote  string
	}{
		{
			name:      "string build",
			compose:   "services:\n  app:\n    build: .\n    ports: [\"80:80\"]\n",
			wantBuild: ".",
		},
		{
			name:      "map build",
			compose:   "services:\n  app:\n    build:\n      context: .\n      dockerfile: Dockerfile\n    ports: [\"80:80\"]\n",
			wantBuild: map[string]interface{}{"context": ".", "dockerfile": "Dockerfile"},
		},
		{
			name:      "map build without context, with args and a key kool.cloud.yml does not take",
			compose:   "services:\n  app:\n    build:\n      dockerfile: Dockerfile\n      target: prod\n      args:\n        - VERSION=1\n        - FROM_SHELL\n    ports: [\"80:80\"]\n",
			wantBuild: map[string]interface{}{"context": ".", "dockerfile": "Dockerfile", "args": map[string]interface{}{"VERSION": "1"}},
			wantNote:  "builds with args.FROM_SHELL, target in docker-compose.yml",
		},
		{
			name:      "map args without a value",
			compose:   "services:\n  app:\n    build:\n      context: .\n      args:\n        VERSION: 2\n        FROM_SHELL:\n    ports: [\"80:80\"]\n",
			wantBuild: map[string]interface{}{"context": ".", "args": map[string]interface{}{"VERSION": 2}},
			wantNote:  "builds with args.FROM_SHELL in docker-compose.yml",
		},
		{
			name:      "variables are kept as written, never filled in from this shell",
			compose:   "services:\n  app:\n    build:\n      context: .\n      args:\n        NPM_TOKEN: ${KOOL_TEST_NPM_TOKEN}\n    ports: [\"80:80\"]\n  worker:\n    image: registry.test/app:${KOOL_TEST_TAG}\n",
			wantBuild: map[string]interface{}{"context": ".", "args": map[string]interface{}{"NPM_TOKEN": "${KOOL_TEST_NPM_TOKEN}"}},
			wantNote:  "Service 'worker' runs image 'registry.test/app:${KOOL_TEST_TAG}', named with variables",
		},
		{
			name:      "image only",
			compose:   "services:\n  app:\n    image: nginx:alpine\n    ports: [\"80:80\"]\n",
			wantImage: "nginx:alpine",
		},
		{
			name:      "image with bind mounts, no Dockerfile written",
			compose:   "services:\n  app:\n    image: nginx:alpine\n    ports: [\"80:80\"]\n    volumes: [\"./public:/usr/share/nginx/html\"]\n",
			wantImage: "nginx:alpine",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("KOOL_TEST_NPM_TOKEN", "a-secret-value")
			t.Setenv("KOOL_TEST_TAG", "local")
			s, dir, err := newHeadlessSetup(t, tc.compose, tc.args...)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			app := parsedCloudYml(t, dir)["app"]
			if !reflect.DeepEqual(app["build"], tc.wantBuild) {
				t.Errorf("build: expected %#v, got %#v\n%s", tc.wantBuild, app["build"], readCloudYml(t, dir))
			}
			if !reflect.DeepEqual(app["image"], tc.wantImage) {
				t.Errorf("image: expected %#v, got %#v\n%s", tc.wantImage, app["image"], readCloudYml(t, dir))
			}

			out := strings.Join(s.shell.(*shell.FakeShell).InfoLines, "\n")
			if tc.wantNote != "" && !strings.Contains(out, tc.wantNote) {
				t.Errorf("expected the note %q, got:\n%s", tc.wantNote, out)
			}
			if config := readCloudYml(t, dir); strings.Contains(config, "a-secret-value") || strings.Contains(config, ":local") {
				t.Errorf("a value of this shell was written into kool.cloud.yml:\n%s", config)
			}
			if strings.Contains(out, "builds its image from ''") {
				t.Errorf("the Dockerfile a build reads must be named:\n%s", out)
			}

			// what setup writes passes the CLI's own check
			config, err := cloud.ParseCloudConfig(dir, setup.KoolDeployFile)
			if err != nil {
				t.Fatal(err)
			}
			if err := cloud.ValidateConfig(config); err != nil {
				t.Errorf("the kool.cloud.yml setup wrote is refused: %v", err)
			}
		})
	}
}

func TestCloudSetupCreateDockerfileBuildsInsteadOfTheImage(t *testing.T) {
	compose := "services:\n  web:\n    image: nginx:alpine\n    ports: [\"80\"]\n    volumes:\n      - ./public:/usr/share/nginx/html\n"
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

	web := parsedCloudYml(t, dir)["web"]
	if web["build"] != "." {
		t.Errorf("expected build: . for the Dockerfile written:\n%s", readCloudYml(t, dir))
	}
	if _, has := web["image"]; has {
		t.Errorf("the image is the Dockerfile's base now, not what the service runs:\n%s", readCloudYml(t, dir))
	}
}

// the questions in a terminal take the same path: the build is kept too
func TestCloudSetupInteractiveKeepsTheComposeBuild(t *testing.T) {
	t.Setenv("COMPOSE_FILE", "")
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services:\n  app:\n    build: .\n    ports: [\"80:80\"]\n  cache:\n    image: redis:7\n"), 0o644); err != nil {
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
	}
	s := &KoolCloudSetup{*(newDefaultKoolService().Fake()), setup.NewDefaultCloudSetupParser(dir), prompts, env, true, (&fakeAgentRules{}).write, &KoolCloudSetupFlags{}}
	s.shell.(*shell.FakeShell).MockIsTerminal = true

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(prompts.CalledConfirm) == 0 {
		t.Fatal("expected the questions asked in a terminal")
	}

	services := parsedCloudYml(t, dir)
	if services["app"]["build"] != "." {
		t.Errorf("expected build: . on app:\n%s", readCloudYml(t, dir))
	}
	if services["cache"]["image"] != "redis:7" {
		t.Errorf("expected image: redis:7 on cache:\n%s", readCloudYml(t, dir))
	}
}

func TestCloudBuildFromCompose(t *testing.T) {
	build, dockerfile, dropped, err := cloudBuildFromCompose(map[interface{}]interface{}{
		"context":    "./api",
		"dockerfile": "Dockerfile.prod",
		"args":       map[interface{}]interface{}{"N": 1},
		"cache_from": []interface{}{"x"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]interface{}{"context": "./api", "dockerfile": "Dockerfile.prod", "args": map[string]interface{}{"N": 1}}
	if !reflect.DeepEqual(build, want) {
		t.Errorf("expected %#v, got %#v", want, build)
	}
	if dockerfile != filepath.Join("api", "Dockerfile.prod") {
		t.Errorf("docker-compose reads dockerfile from the context, got %q", dockerfile)
	}
	if !reflect.DeepEqual(dropped, []string{"cache_from"}) {
		t.Errorf("expected cache_from dropped, got %v", dropped)
	}

	if _, _, _, err := cloudBuildFromCompose([]interface{}{"."}); err == nil {
		t.Error("expected a build that is neither a folder nor a map refused")
	}
}
