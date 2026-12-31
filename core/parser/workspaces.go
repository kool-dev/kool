package parser

import (
	"fmt"
	"strings"

	"gopkg.in/yaml.v3"
)

// WorkspaceConfig accepts both workspaces: [app] and the expanded mapping.
type WorkspaceConfig struct {
	Services []string  `yaml:"services,omitempty"`
	Hooks    yaml.Node `yaml:"hooks,omitempty"`
}

func (w *WorkspaceConfig) UnmarshalYAML(node *yaml.Node) error {
	type config WorkspaceConfig
	var parsed config
	switch node.Kind {
	case yaml.SequenceNode:
		if err := node.Decode(&parsed.Services); err != nil {
			return err
		}
	case yaml.MappingNode:
		for i := 0; i < len(node.Content); i += 2 {
			switch key := node.Content[i].Value; key {
			case "services", "hooks", "<<":
			default:
				return fmt.Errorf("unknown workspaces.%s: expected services or hooks", key)
			}
		}
		if err := node.Decode(&parsed); err != nil {
			return err
		}
	default:
		return fmt.Errorf("workspaces: expected a service list or a mapping with services and hooks")
	}
	*w = WorkspaceConfig(parsed)
	return nil
}

func (w WorkspaceConfig) MarshalYAML() (any, error) {
	if w.Hooks.IsZero() {
		return w.Services, nil
	}
	type config WorkspaceConfig
	return config(w), nil
}

// HookCommands validates lifecycle steps only when hooks are enabled. This
// keeps --no-hooks available to recover from a broken hook definition.
func (w WorkspaceConfig) HookCommands() (map[string][]string, error) {
	if w.Hooks.IsZero() {
		return nil, nil
	}
	var groups []map[string]yaml.Node
	switch w.Hooks.Kind {
	case yaml.MappingNode:
		groups = make([]map[string]yaml.Node, 1)
		if err := w.Hooks.Decode(&groups[0]); err != nil {
			return nil, err
		}
	case yaml.SequenceNode:
		if err := w.Hooks.Decode(&groups); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("workspaces.hooks: expected a phase mapping or list of phase mappings")
	}
	commands := map[string][]string{}
	for _, group := range groups {
		for event, node := range group {
			switch event {
			case "precreate", "postcreate", "preremove", "postremove":
			default:
				return nil, fmt.Errorf("unknown workspace hook workspaces.hooks.%s", event)
			}
			steps := node.Content
			if node.Kind != yaml.SequenceNode {
				steps = []*yaml.Node{&node}
			}
			for _, step := range steps {
				if step.Kind == yaml.MappingNode && len(step.Content) == 2 && step.Content[0].Value == "run" {
					step = step.Content[1]
				}
				if step.Kind != yaml.ScalarNode || step.ShortTag() != "!!str" || strings.TrimSpace(step.Value) == "" {
					return nil, fmt.Errorf("workspaces.hooks.%s step %d: expected a command or run: COMMAND", event, len(commands[event])+1)
				}
				commands[event] = append(commands[event], step.Value)
			}
		}
	}
	return commands, nil
}
