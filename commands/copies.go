package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/workspace"

	"github.com/spf13/cobra"
)

func stopCopy(path string) error {
	cfg, err := parser.LoadKoolYaml(path)
	if errors.Is(err, parser.ErrKoolYmlNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if len(cfg.Workspaces.Services) == 0 {
		return nil
	}
	return shell.RecursiveCall([]string{"-w", path, "stop"}, strings.NewReader(""), io.Discard, os.Stderr)
}

func addWorkspace(root *cobra.Command) {
	group := &cobra.Command{Use: "workspace", Short: "Manage independent copy-on-write checkouts", Example: "kool workspace create feature --copy\nkool workspace list\nkool workspace remove feature --force"}
	var allowCopy, force bool
	for _, op := range []struct {
		use, desc string
		n         int
	}{
		{"create NAME", "Clone the current checkout, including ignored files and local history", 1},
		{"list", "List registered workspace paths", 0},
		{"remove NAME", "Stop and discard a registered workspace", 1},
		{"gc", "Forget missing workspaces without deleting files", 0},
	} {
		var noHooks bool
		cmd := &cobra.Command{Use: op.use, Short: op.desc, Args: cobra.ExactArgs(op.n), RunE: func(cmd *cobra.Command, args []string) error {
			cwd, err := os.Getwd()
			if err != nil {
				return err
			}
			var result any
			var hooks workspace.Hooks
			if !noHooks && (cmd.Name() == "create" || cmd.Name() == "remove") {
				hooks, err = workspaceHooks(cmd, cwd)
				if err != nil {
					return err
				}
			}
			switch cmd.Name() {
			case "create":
				result, err = hooks.Create(cwd, args[0], allowCopy)
			case "list", "gc":
				result, err = workspace.List(cwd, cmd.Name() == "gc")
			case "remove":
				err = hooks.Remove(cwd, args[0], force, stopCopy)
				result = "Removed " + args[0]
			}
			if err != nil {
				return err
			}
			if shell.NewShell().IsJSONOutput() {
				return json.NewEncoder(cmd.OutOrStdout()).Encode(result)
			}
			if paths, ok := result.([]string); ok {
				for _, p := range paths {
					if _, err = fmt.Fprintln(cmd.OutOrStdout(), p); err != nil {
						return err
					}
				}
				return nil
			}
			_, err = fmt.Fprintln(cmd.OutOrStdout(), result)
			return err
		}}
		if cmd.Name() == "create" || cmd.Name() == "remove" {
			cmd.Flags().BoolVar(&noHooks, "no-hooks", false, "Skip lifecycle commands from kool.yml")
		}
		switch cmd.Name() {
		case "create":
			cmd.Flags().BoolVar(&allowCopy, "copy", false, "Allow a full copy when cloning is unavailable")
		case "remove":
			cmd.Flags().BoolVar(&force, "force", false, "Confirm deletion of files and Git history")
		}
		group.AddCommand(cmd)
	}
	root.AddCommand(group)
}
