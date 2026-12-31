package commands

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/workspace"
)

// A workspace command may itself be a script running inside another copy.
// Drop the generated compose file and dotenv values, retaining shell overrides.
func checkoutEnv() []string {
	if os.Getenv("KOOL_DIRECTORY_INITIALIZED") == "" {
		return os.Environ()
	}
	remove := map[string]bool{environment.EnvFileKeysVar: true, "KOOL_DIRECTORY_INITIALIZED": true}
	for _, key := range append(directoryKeys(), strings.Split(os.Getenv(environment.EnvFileKeysVar), ",")...) {
		remove[strings.ToUpper(key)] = true
	}
	var env []string
	for _, entry := range os.Environ() {
		key, _, _ := strings.Cut(entry, "=")
		if !remove[strings.ToUpper(key)] && !strings.HasPrefix(key, "KOOL_ORIGINAL_") {
			env = append(env, entry)
		}
	}
	for _, key := range []string{"COMPOSE_FILE", "COMPOSE_PROJECT_NAME", "KOOL_GLOBAL_NETWORK", "KOOL_NAME"} {
		if value := os.Getenv("KOOL_ORIGINAL_" + key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	return env
}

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
	commands, err := cfg.Workspaces.HookCommands()
	if err != nil || len(commands) == 0 {
		return nil, err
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
			child := hookCommand(cmd.Context(), line)
			child.Dir = dir
			child.Env = append(checkoutEnv(),
				"PWD="+dir, "KOOL_OUTPUT=text", "KOOL_EXE="+exe,
				"KOOL_HOOK_EVENT="+event, "KOOL_HOOK_SOURCE="+source,
				"KOOL_HOOK_NAME="+filepath.Base(path), "KOOL_HOOK_WORKSPACE="+path,
				"KOOL_HOOK_REGISTRY="+filepath.Dir(path),
			)
			if cmd.Context().Done() != nil {
				isolateTool(child)
			}
			// Keep workspace paths and JSON on stdout machine-readable.
			child.Stdout, child.Stderr = cmd.ErrOrStderr(), cmd.ErrOrStderr()
			if err := child.Run(); err != nil {
				return fmt.Errorf("workspaces.hooks.%s step %d: %w", event, i+1, err)
			}
		}
		return nil
	}, nil
}
