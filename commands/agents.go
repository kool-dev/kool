package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/terminal"
	"github.com/spf13/cobra"
)

// KoolAgentsInstallFlags holds the flags for the kool agents install command
type KoolAgentsInstallFlags struct {
	Agents []string
	All    bool
	Yes    bool
	DryRun bool
	Global bool
	NoMCP  bool
}

// agentsPrompter asks which agents to install for
type agentsPrompter interface {
	SelectAgents(options []agents.Target, preselected []agents.Target) ([]agents.Target, error)
}

// agentsFetcher downloads the skills bundle
type agentsFetcher interface {
	IndexURL() string
	Fetch(context.Context) (*agents.Bundle, error)
}

// KoolAgentsInstall holds handlers and functions to implement the agents install command logic
type KoolAgentsInstall struct {
	DefaultKoolService

	Flags *KoolAgentsInstallFlags

	env      environment.EnvStorage
	prompter agentsPrompter
	fetcher  func(baseURL string, env environment.EnvStorage) agentsFetcher
	workDir  func() (string, error)
	homeDir  func() (string, error)
}

type agentsInstallOutputJSON struct {
	Version string          `json:"version"`
	Index   string          `json:"index"`
	Scope   string          `json:"scope"`
	DryRun  bool            `json:"dry_run"`
	Agents  []agents.Result `json:"agents"`
}

// AddKoolAgents adds the kool agents command and its subcommands
func AddKoolAgents(root *cobra.Command) {
	agentsCmd := &cobra.Command{
		Use:   "agents",
		Short: "Set up coding agents (Claude Code, Cursor, Codex, Copilot) to use Kool",
		Long: `Install the Kool skills and rules where your coding agents read them.

The skills and rules are served by https://kool.dev/skills.json.`,
		Args:                  cobra.NoArgs,
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	agentsCmd.AddCommand(NewAgentsInstallCommand(NewKoolAgentsInstall()))
	root.AddCommand(agentsCmd)
}

// NewKoolAgentsInstall creates a new handler for the agents install logic
func NewKoolAgentsInstall() *KoolAgentsInstall {
	return &KoolAgentsInstall{
		*newDefaultKoolService(),
		&KoolAgentsInstallFlags{},
		environment.NewEnvStorage(),
		&surveyAgentsPrompter{},
		newAgentsFetcher,
		os.Getwd,
		os.UserHomeDir,
	}
}

// NewAgentsInstallCommand initializes new kool agents install command
func NewAgentsInstallCommand(install *KoolAgentsInstall) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "install",
		Short: "Install the Kool skills and rules for your coding agents",
		Long: `Install the Kool skills (kool-cloud-deploy, kool-cli) and the Kool rules
where each coding agent reads them. Re-running updates them in place: the skill
files are rewritten, and the rules go between the kool:begin and kool:end
markers, so the rest of the file is left as it is.

If you are a coding agent, run it with --agent and your ID, never without flags:

- Claude Code: kool agents install --agent claude
- Cursor: kool agents install --agent cursor
- OpenAI Codex: kool agents install --agent codex
- GitHub Copilot: kool agents install --agent copilot
- Any other agent that reads AGENTS.md: kool agents install --agent agents

Add --dry-run first to see the files, and --output json to read the result.

Where each agent's files go, in the project (with --global, under your home directory):

- claude: .claude/skills/, a section in CLAUDE.md (--global: ~/.claude/skills/, ~/.claude/CLAUDE.md)
- cursor: .cursor/skills/, .cursor/rules/kool.mdc (--global: ~/.cursor/skills/ only)
- codex: .agents/skills/, a section in AGENTS.md (--global: ~/.agents/skills/, $CODEX_HOME/AGENTS.md or ~/.codex/AGENTS.md)
- copilot: .github/skills/, a section in .github/copilot-instructions.md (--global: ~/.copilot/skills/, ~/.copilot/copilot-instructions.md, or under $COPILOT_HOME)
- agents: .agents/skills/, a section in AGENTS.md (--global: ~/.agents/skills/ only)

Claude Code and Cursor also offer each skill as a slash command (/kool-cloud-deploy).

It also registers the Kool MCP server (https://kool.dev/mcp, streamable HTTP).
Only its URL is written: your agent signs you in to kool.dev with OAuth, and no
token is stored. Other servers and keys in the file are kept, in order (the file
is re-indented with 2 spaces); a file that is not plain JSON, is a symbolic link,
or has a "kool" server with another URL, is left alone and kool prints what to
do instead. --no-mcp skips this.

- claude: .mcp.json (--global: prints 'claude mcp add --transport http --scope user kool https://kool.dev/mcp')
- cursor: .cursor/mcp.json (--global: ~/.cursor/mcp.json)
- codex: prints 'codex mcp add kool --url https://kool.dev/mcp' (Codex keeps it in its TOML config)
- copilot: .mcp.json when the project has one (the Copilot CLI reads it first), else .github/mcp.json (--global: prints 'copilot mcp add --transport http kool https://kool.dev/mcp')
- agents: prints the server URL to add in your agent's MCP settings

Without --agent or --all, kool asks which agents to set up in a terminal,
pre-selecting the ones it finds (.claude, .cursor, .codex, AGENTS.md...);
--yes takes the ones it finds without asking. Without a terminal it never asks:
it fails and lists these options.`,
		Example: `kool agents install --agent claude
kool agents install --agent claude,cursor --dry-run
kool agents install --all --global
kool agents install --yes --output json`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(install),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringSliceVar(&install.Flags.Agents, "agent", []string{}, "Agents to install for, comma-separated: "+strings.Join(agents.IDs(), ", "))
	cmd.Flags().BoolVar(&install.Flags.All, "all", false, "Install for every supported agent")
	cmd.Flags().BoolVarP(&install.Flags.Yes, "yes", "y", false, "Without --agent or --all, install for the agents found here without asking")
	cmd.Flags().BoolVar(&install.Flags.DryRun, "dry-run", false, "Show which files would be written, and write nothing")
	cmd.Flags().BoolVar(&install.Flags.Global, "global", false, "Install for your user (under your home directory) instead of this project")
	cmd.Flags().BoolVar(&install.Flags.NoMCP, "no-mcp", false, "Don't register the Kool MCP server")

	return
}

// Execute runs the agents install logic
func (a *KoolAgentsInstall) Execute(args []string) (err error) {
	var (
		root     string
		targets  []agents.Target
		bundle   *agents.Bundle
		results  []agents.Result
		site     agentsSite
		jsonMode = a.Shell().IsJSONOutput()
	)

	if site, err = resolveAgentsSite(a.env, a.Shell()); err != nil {
		return
	}
	fetcher := a.fetcher(site.BaseURL, a.env)

	if a.Flags.Global {
		root, err = a.homeDir()
	} else {
		root, err = a.workDir()
	}
	if err != nil {
		return
	}

	if targets, err = a.chooseTargets(root, jsonMode); err != nil || len(targets) == 0 {
		return
	}

	if bundle, err = fetcher.Fetch(context.Background()); err != nil {
		return
	}

	installer := &agents.Installer{
		Root:   root,
		Global: a.Flags.Global,
		Getenv: a.env.Get,
		DryRun: a.Flags.DryRun,
	}
	if !a.Flags.NoMCP {
		installer.MCPURL = mcpServerURL(site.BaseURL)
	}

	if results, err = installer.Install(bundle, targets); err != nil {
		return
	}

	if jsonMode {
		return a.printJSON(bundle, results)
	}

	a.printText(bundle, results)
	return
}

// chooseTargets resolves the agents to install for from the flags, the
// interactive prompt, or the agents found in root
func (a *KoolAgentsInstall) chooseTargets(root string, jsonMode bool) (targets []agents.Target, err error) {
	if a.Flags.All && len(a.Flags.Agents) > 0 {
		return nil, errors.New("pass either --agent or --all, not both")
	}

	if a.Flags.All {
		return agents.Targets, nil
	}

	if len(a.Flags.Agents) > 0 {
		seen := map[string]bool{}
		for _, id := range a.Flags.Agents {
			t, ok := agents.Find(id)
			if !ok {
				return nil, fmt.Errorf("unknown agent %q: pick from %s, or pass --all", id, strings.Join(agents.IDs(), ", "))
			}
			if !seen[t.ID] {
				seen[t.ID] = true
				targets = append(targets, t)
			}
		}
		return
	}

	detected := agents.Detect(root, a.Flags.Global, a.env.Get)

	if a.Flags.Yes {
		if len(detected) == 0 {
			return nil, fmt.Errorf("no coding agent found here; %s", a.choices())
		}
		return detected, nil
	}

	if jsonMode || !a.Shell().IsTerminal() {
		return nil, fmt.Errorf("no agent chosen, and kool only asks in a terminal; %s", a.choices())
	}

	if targets, err = a.prompter.SelectAgents(agents.Targets, detected); err != nil {
		return
	}

	if len(targets) == 0 {
		a.Shell().Warning("No agent selected; nothing was installed.")
	}

	return
}

// choices tells how to pick agents without a prompt
func (a *KoolAgentsInstall) choices() string {
	msg := fmt.Sprintf("pass --agent with one or more of %s (comma-separated), --all for every one, or --yes for the ones found here", strings.Join(agents.IDs(), ", "))

	if found := agents.Detect(a.rootForHint(), a.Flags.Global, a.env.Get); len(found) > 0 {
		var ids []string
		for _, t := range found {
			ids = append(ids, t.ID)
		}
		msg += fmt.Sprintf(" (found: %s)", strings.Join(ids, ", "))
	}

	if t, ok := agents.Find(agentForClient(api.DetectClient(a.env))); ok {
		msg += fmt.Sprintf("; you seem to be %s: run 'kool agents install --agent %s'", t.Name, t.ID)
	}

	return msg
}

func (a *KoolAgentsInstall) rootForHint() string {
	var root string
	if a.Flags.Global {
		root, _ = a.homeDir()
	} else {
		root, _ = a.workDir()
	}
	return root
}

// agentForClient maps the client the CLI reports to the API to an agent ID
func agentForClient(client string) string {
	switch client {
	case "claude-code":
		return "claude"
	case "cursor":
		return "cursor"
	case "copilot-cli":
		return "copilot"
	}
	return ""
}

func (a *KoolAgentsInstall) printJSON(bundle *agents.Bundle, results []agents.Result) (err error) {
	scope := "project"
	if a.Flags.Global {
		scope = "global"
	}

	var payload []byte
	if payload, err = json.Marshal(agentsInstallOutputJSON{
		Version: bundle.Index.Version,
		Index:   bundle.IndexURL,
		Scope:   scope,
		DryRun:  a.Flags.DryRun,
		Agents:  results,
	}); err != nil {
		return
	}

	a.Shell().Println(string(payload))
	return
}

func (a *KoolAgentsInstall) printText(bundle *agents.Bundle, results []agents.Result) {
	verbs := map[string]string{
		agents.ActionCreate:    "created",
		agents.ActionUpdate:    "updated",
		agents.ActionUnchanged: "unchanged",
	}
	if a.Flags.DryRun {
		verbs[agents.ActionCreate] = "would create"
		verbs[agents.ActionUpdate] = "would update"
	}

	for _, result := range results {
		a.Shell().Println(fmt.Sprintf("%s (%s):", result.Name, result.Agent))
		for _, file := range result.Files {
			a.Shell().Println(fmt.Sprintf("  %-12s %s", verbs[file.Action], file.Path))
		}
		a.printMCP(result.MCP, verbs)
		for _, note := range result.Notes {
			a.Shell().Println("  note: " + note)
		}
	}

	if a.Flags.DryRun {
		a.Shell().Info(fmt.Sprintf("Dry run: nothing was written (Kool skills %s).", bundle.Index.Version))
		return
	}

	a.Shell().Success(fmt.Sprintf("Kool skills %s installed. Ask your agent to deploy with the kool-cloud-deploy skill.", bundle.Index.Version))
}

// printMCP shows an agent's MCP registration: the file written, or the
// command to run instead
func (a *KoolAgentsInstall) printMCP(mcp *agents.MCPResult, verbs map[string]string) {
	if mcp == nil {
		return
	}

	switch mcp.Action {
	case agents.ActionManual:
		if mcp.Command != "" {
			a.Shell().Println(fmt.Sprintf("  %-12s run: %s", "mcp", mcp.Command))
		} else {
			a.Shell().Println(fmt.Sprintf("  %-12s %s", "mcp", mcp.Reason))
		}
	case agents.ActionSkipped:
		a.Shell().Println(fmt.Sprintf("  %-12s %s", "skipped", mcp.Reason))
		if mcp.Command != "" {
			a.Shell().Println(fmt.Sprintf("  %-12s run: %s", "", mcp.Command))
		}
	default:
		a.Shell().Println(fmt.Sprintf("  %-12s %s (MCP server %s)", verbs[mcp.Action], mcp.Path, mcp.Server))
	}

	if mcp.SignIn != "" {
		a.Shell().Println("  sign in:     " + mcp.SignIn)
	}
}

// agentsSite is where skills.json and the MCP server are served, and the
// variable that chose it ("" for kool.dev)
type agentsSite struct {
	BaseURL string
	Source  string
}

// resolveAgentsSite is KOOL_AGENTS_URL, else the site of KOOL_API_URL, else
// kool.dev. Both variables are read from the shell's environment only: a
// .env file in the project must not choose where the skills, the rules and
// the MCP server come from. Another site than kool.dev is announced.
func resolveAgentsSite(env environment.EnvStorage, sh shell.Shell) (site agentsSite, err error) {
	site = agentsSite{BaseURL: agents.DefaultBaseURL}

	var base string
	if base, err = siteURLFromEnv(env, sh, agentsURLEnv, true); err != nil {
		return
	}
	if base != "" {
		site = agentsSite{BaseURL: strings.TrimRight(base, "/"), Source: agentsURLEnv}
	} else {
		var apiURL string
		if apiURL, err = siteURLFromEnv(env, sh, apiURLEnv, true); err != nil {
			return
		}
		if apiURL = strings.TrimRight(apiURL, "/"); strings.HasSuffix(apiURL, "/api") {
			site = agentsSite{BaseURL: strings.TrimSuffix(apiURL, "/api"), Source: apiURLEnv}
		}
	}

	if site.BaseURL == agents.DefaultBaseURL {
		site.Source = ""
	}
	if site.Source != "" {
		sh.Warning(fmt.Sprintf("Using the Kool skills, rules and MCP server of %s (from %s), not kool.dev.", site.BaseURL, site.Source))
	}

	return
}

// mcpServerURL is the Kool MCP server on the same site as skills.json
func mcpServerURL(base string) string {
	if u, err := url.Parse(base); err == nil && u.Scheme != "" && u.Host != "" {
		u.RawQuery, u.Fragment = "", ""
		return u.JoinPath("mcp").String()
	}
	return strings.TrimRight(base, "/") + "/mcp"
}

func newAgentsFetcher(baseURL string, env environment.EnvStorage) agentsFetcher {
	header := http.Header{}
	header.Set("User-Agent", "kool-cli/"+version)
	header.Set("x-kool-cli-version", version)
	header.Set("x-kool-client", api.DetectClient(env))
	header.Set("Accept", "application/json, text/markdown")

	return agents.NewFetcher(baseURL, header)
}

// surveyAgentsPrompter asks with a terminal multi-select
type surveyAgentsPrompter struct{}

func (p *surveyAgentsPrompter) SelectAgents(options []agents.Target, preselected []agents.Target) (selected []agents.Target, err error) {
	var (
		labels   []string
		defaults []string
		answers  []string
		byLabel  = map[string]agents.Target{}
	)

	for _, t := range options {
		label := fmt.Sprintf("%s (%s)", t.Name, t.ID)
		labels = append(labels, label)
		byLabel[label] = t
		for _, d := range preselected {
			if d.ID == t.ID {
				defaults = append(defaults, label)
			}
		}
	}

	prompt := &survey.MultiSelect{
		Message: "Install the Kool skills and rules for which agents?",
		Help:    "Found here are pre-selected. Space toggles, Enter confirms.",
		Options: labels,
		Default: defaults,
	}

	if err = survey.AskOne(prompt, &answers); err != nil {
		if err == terminal.InterruptErr {
			err = shell.ErrUserCancelled
		}
		return
	}

	for _, answer := range answers {
		selected = append(selected, byLabel[answer])
	}

	return
}
