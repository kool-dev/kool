package commands

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"

	"github.com/spf13/cobra"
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
				return fmt.Errorf("workspaces.hooks.%s step %d: %w", event, i+1, err)
			}
		}
		return nil
	}, nil
}
