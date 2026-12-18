package cloud

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestValidateConfigRefusesAServiceWithNothingToRun(t *testing.T) {
	cases := []struct {
		name      string
		compose   string // "" writes no docker-compose.yml
		cloud     string
		sent      []string // COMPOSE_FILE
		usesBuild bool     // --use-build
		services  string   // kool.services.yml
		wantError []string
	}{
		{
			name:      "build only in docker-compose.yml",
			compose:   "services:\n  app:\n    build: .\n",
			cloud:     "services:\n  app:\n    expose: 80\n    public: true\n",
			wantError: []string{"service 'app' builds its image in docker-compose.yml", "Add `build: .` to services.app in kool.cloud.yml"},
		},
		{
			name:      "map build only in docker-compose.yml",
			compose:   "services:\n  app:\n    build:\n      context: .\n      dockerfile: Dockerfile\n",
			cloud:     "services:\n  app: {}\n",
			wantError: []string{"Add `build: {context: ., dockerfile: Dockerfile}` to services.app"},
		},
		{
			name:      "build only in docker-compose.yml, service not in kool.cloud.yml",
			compose:   "services:\n  app:\n    build: .\n  worker:\n    build: .\n",
			cloud:     "services:\n  app:\n    build: .\n",
			wantError: []string{"service 'worker' builds its image in docker-compose.yml"},
		},
		{
			name:      "image in kool.cloud.yml over a build in docker-compose.yml, where the build wins",
			compose:   "services:\n  app:\n    build: .\n",
			cloud:     "services:\n  app:\n    image: nginx\n",
			wantError: []string{"kool.cloud.yml only sets `image`", "Add `build: .` to services.app"},
		},
		{
			name:      "the hint is in the form kool.cloud.yml takes",
			compose:   "services:\n  app:\n    build:\n      context: .\n      target: prod\n      args:\n        - VERSION=1\n",
			cloud:     "services:\n  app: {}\n",
			wantError: []string{"Add `build: {args: {VERSION: \"1\"}, context: .}` to services.app"},
		},
		{
			name:      "--use-build deploys the build's images, nothing is built",
			compose:   "services:\n  app:\n    build: .\n  tooling: {}\n",
			cloud:     "services:\n  app:\n    expose: 80\n",
			usesBuild: true,
			wantError: []string{"service 'tooling' has no `build` or `image`"},
		},
		{
			name:     "imageFrom from kool.services.yml",
			services: "services:\n  app:\n    build: .\n  worker:\n    imageFrom: app\n",
			cloud:    "services:\n  app:\n    build: .\n",
			sent:     []string{"kool.services.yml"},
		},
		{
			name:      "COMPOSE_FILE naming docker-compose.yml",
			compose:   "services:\n  app:\n    build: .\n",
			cloud:     "services:\n  app:\n    image: nginx\n",
			sent:      []string{"./docker-compose.yml", "docker-compose.prod.yml"},
			wantError: []string{"service 'app' builds its image in docker-compose.yml"},
		},
		{
			name:    "COMPOSE_FILE without docker-compose.yml: Kool.dev Cloud merges over nothing",
			compose: "services:\n  app:\n    build: .\n  extra:\n    build: .\n",
			cloud:   "services:\n  app:\n    image: nginx\n",
			sent:    []string{"compose.prod.yml"},
		},
		{
			name:      "neither build nor image anywhere",
			compose:   "services:\n  tooling:\n    command: [\"true\"]\n",
			cloud:     "services:\n  app:\n    expose: 80\n",
			wantError: []string{"service 'app' has no `build` or `image`", "service 'tooling' has no `build` or `image`", "Add `build: .` to services.app in kool.cloud.yml", "`image: <name>:<tag>`"},
		},
		{
			name:      "neither, without docker-compose.yml",
			cloud:     "services:\n  app:\n    expose: 80\n",
			wantError: []string{"service 'app' has no `build` or `image`"},
		},
		{name: "build in kool.cloud.yml", compose: "services:\n  app:\n    build: .\n", cloud: "services:\n  app:\n    build: .\n"},
		{name: "image in kool.cloud.yml", cloud: "services:\n  app:\n    image: nginx\n"},
		{name: "image from docker-compose.yml, merged by Kool.dev Cloud", compose: "services:\n  db:\n    image: mysql:8\n", cloud: "services:\n  db:\n    expose: 3306\n"},
		{name: "deploy: false", compose: "services:\n  app:\n    build: .\n  tooling: {}\n", cloud: "services:\n  app:\n    build: .\n  tooling:\n    deploy: false\n"},
		{name: "imageFrom", compose: "services:\n  app:\n    build: .\n  worker:\n    command: [work]\n", cloud: "services:\n  app:\n    build: .\n  worker:\n    imageFrom: app\n"},
		{name: "managed database", cloud: "services:\n  app:\n    image: nginx\n  database:\n    cloud: true\n  cache:\n    cloud:\n      type: redis\n"},
		{name: "unreadable docker-compose.yml is Kool.dev Cloud's to report", compose: "services: [", cloud: "services:\n  app:\n    expose: 80\n"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.compose != "" {
				if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte(tc.compose), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if tc.services != "" {
				if err := os.WriteFile(filepath.Join(dir, "kool.services.yml"), []byte(tc.services), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte(tc.cloud), 0o644); err != nil {
				t.Fatal(err)
			}

			config, err := ParseCloudConfig(dir, "kool.cloud.yml")
			if err != nil {
				t.Fatal(err)
			}
			config.ComposeFiles = tc.sent
			config.UsesBuild = tc.usesBuild

			err = ValidateConfig(config)
			if len(tc.wantError) == 0 {
				if err != nil {
					t.Errorf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected the config refused")
			}
			for _, want := range tc.wantError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("expected %q in:\n%v", want, err)
				}
			}
		})
	}
}
