package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
	"github.com/spf13/cobra"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/redact"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/workspace"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/proxy"
)

func deploymentStatusCommand() *cobra.Command {
	return &cobra.Command{Use: "deployment-status ID", Short: "Check a deployment by numeric ID", Args: cobra.ExactArgs(1), RunE: func(c *cobra.Command, a []string) error {
		id, e := strconv.Atoi(a[0])
		if e != nil || id <= 0 {
			return errors.New("expected a positive deployment ID")
		}
		created := new(api.DeployCreateResponse)
		created.Deploy.ID = id
		result, e := checkDeployStatus(c.Context(), created)
		if e != nil {
			return e
		}
		reason := redact.Text(result.Error)
		if shell.NewShell().IsJSONOutput() {
			return json.NewEncoder(c.OutOrStdout()).Encode(object{
				"id": id, "status": result.Status, "url": result.Url, "error": reason,
				"hint": redact.Text(result.Hint), "detail": redact.Text(result.Detail),
			})
		}
		_, e = fmt.Fprintln(c.OutOrStdout(), result.Status, result.Url, reason)
		return e
	}}
}

type object = map[string]any
type toolSpec struct{ name, description, required, optional string }

func (t toolSpec) schema() object {
	props := object{}
	for _, key := range strings.Fields(t.required + " " + t.optional) {
		switch key {
		case "confirm":
			props[key] = object{"type": "boolean", "const": true, "description": "Only after explicit user approval"}
		case "allow_copy":
			props[key] = object{"type": "boolean"}
		case "id":
			props[key] = object{"type": "integer", "minimum": 1, "maximum": 9007199254740991}
		case "tail":
			props[key] = object{"type": "integer", "minimum": 1, "maximum": 500}
		default:
			pattern := `^[A-Za-z0-9_+][A-Za-z0-9_.+-]*$`
			if t.name == "script_run" {
				pattern = `^[^\s-][^\s]*$`
			}
			props[key] = object{"type": "string", "minLength": 1, "maxLength": 255, "pattern": pattern}
		}
	}
	return object{"type": "object", "properties": props, "required": strings.Fields(t.required), "additionalProperties": false}
}

func addMCP(root *cobra.Command) {
	var copies, run, cloud, deploy bool
	cmd := &cobra.Command{Use: "mcp", Short: "Serve local tools over MCP stdio in this trusted checkout", Args: cobra.NoArgs, RunE: func(c *cobra.Command, _ []string) error {
		if deploy && !cloud {
			return errors.New("--allow-deploy requires --cloud")
		}
		specs := []toolSpec{
			{"guide", "Read offline guidance; topic list shows the index", "", "topic"},
			{"project_info", "Identify the checkout and Compose project", "", ""},
			{"preset_list", "List bundled presets", "", ""},
			{"recipe_list", "List bundled recipes", "", ""},
			{"worktree_list", "List registered Kool copies", "", ""},
			{"script_list", "List available script names", "", ""},
			{"status", "Inspect local Compose services", "", ""},
			{"logs", "Read local logs (default 25 lines per service); may contain secrets", "", "service tail"},
			{"proxy_list", "List configured proxy routes", "", ""},
			{"proxy_status", "Inspect listener containers", "", ""},
		}
		if copies {
			hookNotice := ""
			if run {
				hookNotice = ". Runs configured host hooks; review kool.yml before approval."
			}
			specs = append(specs,
				toolSpec{"worktree_create", "Clone files, secrets and Git history; allow_copy permits full copies" + hookNotice, "name confirm", "allow_copy"},
				toolSpec{"worktree_remove", "Stop and permanently delete a copy including local commits" + hookNotice, "name confirm", ""},
			)
		}
		if run {
			specs = append(specs, toolSpec{"script_run", "Execute a reviewed script with host privileges", "name confirm", ""})
			for _, action := range []string{"start", "stop", "restart"} {
				specs = append(specs, toolSpec{action, action + " Compose services; can affect workspaces", "confirm", "service"})
			}
		}
		if cloud {
			specs = append(specs, toolSpec{"deployments", "Fetch deployment status", "id", ""}, toolSpec{"cloud_logs", "Read Cloud logs; may contain secrets", "service domain", "tail"})
		}
		if deploy {
			specs = append(specs, toolSpec{"deploy", "Deploy to the approved live domain", "domain confirm", ""})
		}
		s := mcp.NewServer(&mcp.Implementation{Name: "kool", Version: version}, nil)
		for _, spec := range specs {
			tool := &mcp.Tool{Name: spec.name, Description: spec.description, InputSchema: spec.schema(), Annotations: &mcp.ToolAnnotations{ReadOnlyHint: !strings.Contains(spec.required, "confirm")}}
			mcp.AddTool(s, tool, func(ctx context.Context, _ *mcp.CallToolRequest, args object) (*mcp.CallToolResult, any, error) {
				result, err := localTool(ctx, spec.name, args, run)
				return nil, result, err
			})
		}
		return s.Run(c.Context(), &mcp.StdioTransport{})
	}}
	cmd.Flags().BoolVar(&copies, "allow-workspaces", false, "Allow creating and deleting copies")
	cmd.Flags().BoolVar(&run, "allow-run", false, "Allow scripts, service changes and hooks on permitted workspace operations")
	cmd.Flags().BoolVar(&cloud, "cloud", false, "Allow Cloud status and logs")
	cmd.Flags().BoolVar(&deploy, "allow-deploy", false, "Allow deployment with --cloud")
	root.AddCommand(cmd)
	// Environment initialization mutates process globals. Isolate it in the same
	// short-lived CLI process used for other project-dependent MCP operations.
	root.AddCommand(&cobra.Command{Use: "local-inspect KIND [SCRIPT]", Hidden: true, Args: cobra.RangeArgs(1, 2), RunE: func(c *cobra.Command, args []string) error {
		env := environment.NewEnvStorage()
		var value any
		switch args[0] {
		case "project_info":
			environment.InitSourceProject(env, env.Get("PWD"))
			config, _ := parser.FindKoolYaml(".")
			value = object{"directory": env.Get("PWD"), "config": config, "workspace_error": env.Get("KOOL_WORKSPACE_ERROR"), "workspace": env.Get("KOOL_WORKSPACE_NAME"), "compose_project": currentProject(env), "proxy_host": env.Get("KOOL_PROXY_HOST")}
		case "script_list":
			names, _ := availableScripts(NewKoolRun())
			slices.Sort(names)
			value = object{"scripts": append([]string{}, names...)}
		case "script_run":
			if len(args) != 2 {
				return errors.New("expected script name")
			}
			result, e := scriptSteps(args[1])
			if e != nil {
				return e
			}
			value = result
		case "proxy_list", "proxy_status":
			routes, e := proxy.Inspect(env, args[0] == "proxy_status")
			if e != nil {
				return e
			}
			value = object{"routes": routes}
		default:
			return errors.New("unknown inspection")
		}
		return json.NewEncoder(c.OutOrStdout()).Encode(value)
	}})
}

const toolLimit = 256 << 10

// Run inside the isolated CLI child. Use the regular parser and shell so
// project precedence, redirects and recursive Kool commands stay consistent.
func scriptSteps(name string) (object, error) {
	run := NewKoolRun()
	run.Shell().SetOutStream(os.Stderr)
	run.Shell().SetErrStream(os.Stderr)
	names, ok := availableScripts(run)
	if !ok || !slices.Contains(names, name) {
		return nil, errors.New("unknown script")
	}
	run.Shell().SetInStream(strings.NewReader(""))
	if err := run.parseScript(name); err != nil {
		return nil, err
	}
	steps := []object{}
	remaining := toolLimit
	for i, command := range run.commands {
		var out, diag limitedOutput
		run.Shell().SetOutStream(&out)
		run.Shell().SetErrStream(&diag)
		err := run.Shell().Interactive(command)
		remaining -= out.data.Len() + diag.data.Len()
		if remaining < 0 {
			return nil, errors.New("script output exceeded 256 KiB")
		}
		if err != nil {
			return nil, fmt.Errorf("step %d: %w: %s%s", i+1, err, out.String(), diag.String())
		}
		steps = append(steps, object{"stdout": out.String(), "stderr": diag.String()})
	}
	return object{"steps": steps, "exit_code": 0}, nil
}

type limitedOutput struct{ data bytes.Buffer }

func (b *limitedOutput) String() string { return b.data.String() }

func (b *limitedOutput) Write(p []byte) (int, error) {
	n := min(len(p), toolLimit+1-b.data.Len())
	b.data.Write(p[:n])
	return len(p), nil
}

func localTool(ctx context.Context, tool string, a object, allowRun bool) (object, error) {
	cwd, e := os.Getwd()
	if e != nil {
		return nil, e
	}
	name, _ := a["name"].(string)
	service, _ := a["service"].(string)
	domain, _ := a["domain"].(string)
	tail := "25"
	if a["tail"] != nil {
		tail = fmt.Sprint(a["tail"])
	}
	var args []string
	structured := false
	switch tool {
	case "guide":
		topic, _ := a["topic"].(string)
		return guide(topic)
	case "preset_list", "recipe_list":
		files, key := bundled, "presets"
		if tool == "recipe_list" {
			files, key = recipesFS, "recipes"
		}
		entries, err := fs.ReadDir(files, key)
		if err != nil {
			return nil, err
		}
		names := []string{}
		for _, entry := range entries {
			names = append(names, strings.TrimSuffix(entry.Name(), ".yml"))
		}
		return object{key: names}, nil
	case "worktree_list":
		paths, err := workspace.List(cwd, false)
		return object{"workspaces": paths}, err
	case "worktree_create":
		args = []string{"workspace", "create", name, "--output=json"}
		if a["allow_copy"] == true {
			args = append(args, "--copy")
		}
		if !allowRun {
			args = append(args, "--no-hooks")
		}
	case "worktree_remove":
		args = []string{"workspace", "remove", name, "--force"}
		if !allowRun {
			args = append(args, "--no-hooks")
		}
	case "script_run":
		args = []string{"local-inspect", "script_run", "--", name}
		structured = true
	case "status":
		args = []string{"status"}
		structured = true
	case "logs", "start", "stop", "restart":
		args = []string{tool}
		if tool == "logs" {
			args = append(args, "--tail", tail)
		}
		if service != "" {
			args = append(args, service)
		}
	case "deployments":
		args = []string{"cloud", "deployment-status", fmt.Sprintf("%.0f", a["id"])}
		structured = true
	case "cloud_logs":
		args = []string{"cloud", "logs", service, "--json", "--domain", domain, "--tail", tail}
	case "deploy":
		args = []string{"cloud", "deploy", "--domain", domain}
		structured = true
	default:
		args = []string{"local-inspect", tool}
		structured = true
	}
	exe, e := os.Executable()
	if e != nil {
		return nil, e
	}
	if structured && tool != "script_run" {
		args = append([]string{"--output=json"}, args...)
	}
	// Deploy has its own server-aware deadline. Mutations can involve long
	// builds or full copies; let the caller set their cancellation budget.
	if a["confirm"] != true {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
	}
	cmd := exec.CommandContext(ctx, exe, args...)
	isolateTool(cmd)
	if tool == "deploy" {
		cmd.Env = append(cmd.Environ(), "KOOL_MCP_DEPLOY=1")
	}
	cmd.WaitDelay = time.Second
	if tool == "worktree_create" || tool == "worktree_remove" {
		// Closing stdin cancels the clone or hook and lets the child unwind
		// its registry transaction before returning to the client.
		input, err := cmd.StdinPipe()
		if err != nil {
			return nil, err
		}
		cmd.Env = append(cmd.Environ(), "KOOL_CANCEL_ON_EOF=1")
		cmd.Cancel = input.Close
		cmd.WaitDelay = 30 * time.Second
	}
	var stdout, stderr limitedOutput
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	e = cmd.Run()
	if ctx.Err() != nil {
		if tool == "deploy" {
			for line := range strings.Lines(stderr.String()) {
				if value, ok := strings.CutPrefix(strings.TrimSpace(line), "KOOL_DEPLOY_ID="); ok {
					if id, err := strconv.Atoi(value); err == nil && id > 0 {
						return nil, fmt.Errorf("%w; deployment %d may still be running, check deployments before retrying", ctx.Err(), id)
					}
				}
			}
		}
		return nil, fmt.Errorf("%w; check current state before retrying", ctx.Err())
	}
	if stdout.data.Len()+stderr.data.Len() > toolLimit {
		return nil, errors.New("tool output exceeded 256 KiB; narrow the request")
	}
	if e != nil {
		return nil, fmt.Errorf("%w: %s%s", e, stdout.String(), stderr.String())
	}
	if structured {
		var result object
		e = json.Unmarshal(stdout.data.Bytes(), &result)
		if tool == "deployments" && e == nil {
			status, _ := result["status"].(string)
			if status == "" {
				return nil, errors.New("missing deployment status")
			}
			return object{"deploy_id": a["id"], "status": status}, nil
		}
		return result, e
	}
	if tool == "worktree_remove" {
		return object{"removed": name}, nil
	}
	if tool == "worktree_create" {
		var path string
		if err := json.Unmarshal(stdout.data.Bytes(), &path); err != nil {
			return nil, err
		}
		return object{"directory": path}, nil
	}
	result := object{"exit_code": 0, "stdout": stdout.String(), "stderr": stderr.String()}
	return object{"exit_code": 0, "steps": []object{result}}, nil
}
