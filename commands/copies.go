package commands

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"

	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/privatedir"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/workspace"
	"kool-dev/kool/services/proxy"

	"github.com/spf13/cobra"
)

type copyRuntime struct {
	Project, Driver string
}

func runtimeDirectory(path string) string {
	return filepath.Join(filepath.Dir(path), ".runtime", filepath.Base(path))
}

// Record every project before Compose can create resources. A later start
// may use a different project name or switch proxy drivers.
func recordCopyRuntime(env environment.EnvStorage) error {
	if !isWorkspace(env) || env.Get("KOOL_WORKSPACE_PROVIDER") != "kool" {
		return nil
	}
	path := env.Get("KOOL_WORKSPACE_PATH")
	if src, err := workspace.Source(path); err != nil || src == "" {
		return errors.New("workspace registration changed")
	}
	dir := runtimeDirectory(path)
	if err := privatedir.Ensure(filepath.Dir(dir)); err != nil {
		return err
	}
	if err := privatedir.Ensure(dir); err != nil {
		return err
	}
	r := copyRuntime{Project: currentProject(env)}
	if proxyEnabled(env) {
		r.Driver = "native"
		if env.Get("KOOL_PROXY_DRIVER") == "caddy" {
			r.Driver = "caddy"
		}
	}
	data, err := json.Marshal(r)
	if err != nil {
		return err
	}
	file := filepath.Join(dir, fmt.Sprintf("%x", sha256.Sum256(data)))
	return os.WriteFile(file, data, 0600)
}

func stopCopy(path string) error {
	dir := runtimeDirectory(path)
	for _, d := range []string{filepath.Dir(dir), dir} {
		if err := privatedir.Check(d); errors.Is(err, os.ErrNotExist) {
			return nil
		} else if err != nil {
			return err
		}
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		file := filepath.Join(dir, entry.Name())
		data, err := os.ReadFile(file)
		if err != nil {
			return err
		}
		var r copyRuntime
		if json.Unmarshal(data, &r) != nil || r.Project == "" || entry.Name() != fmt.Sprintf("%x", sha256.Sum256(data)) {
			return errors.New("invalid workspace runtime record")
		}
		cmd := exec.Command("docker", "compose", "--project-name", r.Project, "down", "--remove-orphans")
		cmd.Dir, cmd.Env, cmd.Stderr = path, append(checkoutEnv(), "PWD="+path), os.Stderr
		if err = cmd.Run(); err != nil {
			return fmt.Errorf("stop workspace project %s: %w", r.Project, err)
		}
		if r.Driver != "" {
			sh := shell.NewShell()
			env := environment.NewEnvStorage()
			manager := proxy.Local(sh, proxyDriverEnv{env, r.Driver})
			if err = manager.RemoveProject(r.Project, nil); err != nil {
				return err
			}
		}
		if err = os.Remove(file); err != nil {
			return err
		}
	}
	return os.Remove(dir)
}

type proxyDriverEnv struct {
	environment.EnvStorage
	driver string
}

func (e proxyDriverEnv) Get(key string) string {
	if key == "KOOL_PROXY_DRIVER" {
		return e.driver
	}
	return e.EnvStorage.Get(key)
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
			if os.Getenv("KOOL_CANCEL_ON_EOF") == "1" {
				_ = os.Unsetenv("KOOL_CANCEL_ON_EOF")
				ctx, cancel := context.WithCancel(cmd.Context())
				defer cancel()
				cmd.SetContext(ctx)
				go func() { _, _ = io.Copy(io.Discard, os.Stdin); cancel() }()
			}
			var hooks workspace.Hooks
			if !noHooks && (cmd.Name() == "create" || cmd.Name() == "remove") {
				hooks, err = workspaceHooks(cmd, cwd)
				if err != nil {
					return err
				}
			}
			switch cmd.Name() {
			case "create":
				result, err = hooks.CreateContext(cmd.Context(), cwd, args[0], allowCopy)
			case "list", "gc":
				result, err = workspace.List(cwd, cmd.Name() == "gc")
			case "remove":
				err = hooks.Remove(cwd, args[0], force, func(path string) error {
					if e := cmd.Context().Err(); e != nil {
						return e
					}
					return stopCopy(path)
				})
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
