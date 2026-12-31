package parser

import (
	"slices"
	"testing"

	"gopkg.in/yaml.v3"
)

func TestWorkspaceForms(t *testing.T) {
	for _, tt := range []struct {
		config               string
		services, postcreate []string
	}{
		{"[app, node]", []string{"app", "node"}, nil},
		{"{services: [app, node], hooks: []}", []string{"app", "node"}, nil},
		{"{services: [], hooks: []}", nil, nil},
		{"{services: [app], hooks: {postcreate: [first, {run: second}]}}", []string{"app"}, []string{"first", "second"}},
		{"{hooks: [{postcreate: first}, {postcreate: second}]}", nil, []string{"first", "second"}},
	} {
		t.Run(tt.config, func(t *testing.T) {
			raw := []byte("workspaces: " + tt.config)
			for range 2 {
				var cfg KoolYaml
				if err := yaml.Unmarshal(raw, &cfg); err != nil {
					t.Fatal(err)
				}
				hooks, err := cfg.Workspaces.HookCommands()
				if err != nil {
					t.Fatal(err)
				}
				if !slices.Equal(cfg.Workspaces.Services, tt.services) || !slices.Equal(hooks["postcreate"], tt.postcreate) {
					t.Fatalf("services=%v hooks=%v", cfg.Workspaces.Services, hooks)
				}
				raw, err = yaml.Marshal(cfg)
				if err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}

func TestInvalidWorkspaces(t *testing.T) {
	for _, value := range []string{"app", "{service: [app]}", "{services: app}", "{hooks: [oops]}", "{hooks: {typo: echo}}", "{hooks: {postcreate: {run: false}}}"} {
		var cfg KoolYaml
		err := yaml.Unmarshal([]byte("workspaces: "+value), &cfg)
		if err == nil {
			_, err = cfg.Workspaces.HookCommands()
		}
		if err == nil {
			t.Errorf("accepted invalid workspaces: %s", value)
		}
	}
}
