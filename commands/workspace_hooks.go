package commands

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/workspace"
)

// Read both phases once from the initiating checkout. Removal never loads
// hook definitions from the copy about to be deleted.
func workspaceHooks(cmd *cobra.Command, source string) (workspace.Hooks, error) {
	cfg, err := parser.LoadKoolYaml(source)
	if errors.Is(err, parser.ErrKoolYmlNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(cfg.Hooks) == 0 {
		return nil, nil
	}
	commands := map[string][]string{}
	for event, node := range cfg.Hooks {
		switch event {
		case "precreate", "postcreate", "preremove", "postremove":
		default:
			return nil, fmt.Errorf("unknown workspace hook %q", event)
		}
		steps := node.Content
		if node.Kind != yaml.SequenceNode {
			steps = []*yaml.Node{&node}
		}
		for i, step := range steps {
			if step.Kind == yaml.MappingNode && len(step.Content) == 2 && step.Content[0].Value == "run" {
				step = step.Content[1]
			}
			if step.Kind != yaml.ScalarNode || step.ShortTag() != "!!str" || strings.TrimSpace(step.Value) == "" {
				return nil, fmt.Errorf("hooks.%s step %d: expected a command or run: COMMAND", event, i+1)
			}
			commands[event] = append(commands[event], step.Value)
		}
	}
	exe, err := os.Executable()
	if err != nil {
		return nil, err
	}
	return func(event, path string) error {
		dir := source
		if event == "postcreate" || event == "preremove" {
			dir = path
		}
		for i, line := range commands[event] {
			var child *exec.Cmd
			if runtime.GOOS == "windows" {
				child = exec.CommandContext(cmd.Context(), "cmd.exe", "/d", "/s", "/c", line)
			} else {
				child = exec.CommandContext(cmd.Context(), "/bin/sh", "-ec", line)
			}
			child.Dir = dir
			child.Env = append(child.Environ(),
				"PWD="+dir, "KOOL_OUTPUT=text", "KOOL_EXE="+exe,
				"KOOL_HOOK_EVENT="+event, "KOOL_HOOK_SOURCE="+source,
				"KOOL_HOOK_NAME="+filepath.Base(path), "KOOL_HOOK_WORKSPACE="+path,
				"KOOL_HOOK_REGISTRY="+filepath.Dir(path),
			)
			// Keep workspace paths and JSON on stdout machine-readable.
			child.Stdout, child.Stderr = cmd.ErrOrStderr(), cmd.ErrOrStderr()
			if err := child.Run(); err != nil {
				return fmt.Errorf("hooks.%s step %d: %w", event, i+1, err)
			}
		}
		return nil
	}, nil
}
