package commands

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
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

// agentsRoute is how the user sets the agent files up: kool writes them, or
// the user's own coding agent merges them from a prompt
type agentsRoute int

const (
	routeInstall agentsRoute = iota
	routePrompt
)

// agentsPrompter asks the interactive questions of kool agents install
type agentsPrompter interface {
	SelectAgents(options []agents.Target, preselected []agents.Target) ([]agents.Target, error)
	ChooseRoute() (agentsRoute, error)
	// ConfirmLaunch asks whether to start an agent CLI with the merge
	// prompt; the default answer is no
	ConfirmLaunch(command string) (bool, error)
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
	lookPath func(string) (string, error)
}

type agentsInstallOutputJSON struct {
	Status  string          `json:"status"`
	Error   string          `json:"error,omitempty"`
	Version string          `json:"version,omitempty"`
	Index   string          `json:"index"`
	Scope   string          `json:"scope"`
	Root    string          `json:"root"`
	DryRun  bool            `json:"dry_run"`
	Found   []agents.Found  `json:"found"`
	Agents  []agents.Result `json:"agents"`
	Notes   []string        `json:"notes,omitempty"`
}

// AddKoolAgents adds the kool agents command and its subcommands
func AddKoolAgents(root *cobra.Command) {
	agentsCmd := &cobra.Command{
		Use:   "agents",
		Short: "Set up coding agents to use Kool",
		Long: `Install the Kool skills and rules where your coding agents (Claude Code,
Cursor, Codex, GitHub Copilot) read them, or print
a prompt for your coding agent to merge them into the files you already have.

The skills and rules are served by https://kool.dev/skills.json.`,
		Args:                  cobra.NoArgs,
		DisableFlagsInUseLine: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cmd.Help()
		},
	}

	agentsCmd.AddCommand(NewAgentsInstallCommand(NewKoolAgentsInstall()))
	agentsCmd.AddCommand(NewAgentsPromptCommand(NewKoolAgentsPrompt()))
	asCommandGroup(agentsCmd)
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
		exec.LookPath,
	}
}

// NewAgentsInstallCommand initializes new kool agents install command
func NewAgentsInstallCommand(install *KoolAgentsInstall) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "install",
		Short: "Install the Kool skills and rules for your coding agents",
		Long: `Install the Kool skills (kool-cloud-deploy, kool-cli) and the Kool rules
where your coding agents read them. kool never replaces a file of yours: it
only adds or updates its own section, between kool:begin and kool:end markers,
and its own skill files.

In a project (run it anywhere inside it: kool finds the git root, or the folder
with kool.yml or docker-compose.yml):

- The rules go into AGENTS.md, which Claude Code (2.1.277 and later), Codex,
  Cursor and GitHub Copilot all read: one marked section, appended after your
  content or updated in place.
- Claude Code reads AGENTS.md only when the project has no CLAUDE.md. An
  existing CLAUDE.md (or .claude/CLAUDE.md) that does not import AGENTS.md gets
  a marked section with the import @AGENTS.md; a CLAUDE.md that is a link to
  AGENTS.md is left as it is. kool never creates CLAUDE.md, Cursor rules or
  .github/copilot-instructions.md.
- The skills go where each chosen agent reads skills:
  claude: .claude/skills/, cursor: .cursor/skills/, codex and agents:
  .agents/skills/, copilot: .github/skills/. A .kool-skills.json there lists
  them, so a later install removes the files a new version drops (never a
  file you changed).
- A file kool must not change (a symbolic link, a read-only file, a broken
  Kool section) is left alone and reported, with the reason.

With --global, under your home directory: claude: ~/.claude/skills/ and a
section in ~/.claude/CLAUDE.md; cursor: ~/.cursor/skills/; codex:
~/.agents/skills/ and a section in $CODEX_HOME/AGENTS.md (or ~/.codex/AGENTS.md);
copilot: ~/.copilot/skills/ and a section in ~/.copilot/copilot-instructions.md
(or under $COPILOT_HOME); agents: ~/.agents/skills/.

It also registers the Kool MCP server (https://kool.dev/mcp, streamable HTTP).
Only its URL is written: your agent signs you in to kool.dev with OAuth, and no
token is stored. The "kool" entry is inserted into the file as it is (its
indentation and line endings kept); a file that is not plain JSON, is a
symbolic link, or has a "kool" server with another URL, is left alone and kool
prints what to do instead. --no-mcp skips this.

- claude: .mcp.json (--global: prints 'claude mcp add --transport http --scope user kool https://kool.dev/mcp')
- cursor: .cursor/mcp.json (--global: ~/.cursor/mcp.json)
- codex: prints 'codex mcp add kool --url https://kool.dev/mcp' (Codex keeps it in its TOML config)
- copilot: .mcp.json when the project has one or claude is installed too (the Copilot CLI reads it first), else .github/mcp.json (--global: prints 'copilot mcp add --transport http kool https://kool.dev/mcp')
- agents: prints the server URL to add in your agent's MCP settings

Which agents: --agent picks them, --all takes every one. Otherwise kool looks at
what the project has (.claude, CLAUDE.md, .cursor, .codex, .github/copilot-*,
AGENTS.md...) and at the agent running it. In a terminal it shows what it found
and asks, pre-selecting those, then asks whether to write the files or to print
a prompt for your agent to merge them (and, if claude or codex is installed,
whether to start it with that prompt). Without a terminal, with --yes or with
--output json, it never asks: it takes the agents it found, or "agents"
(AGENTS.md and .agents/skills/) when it found none.

If you are a coding agent, run it with --agent and your ID: claude, cursor,
codex, copilot, or agents for any other agent that reads AGENTS.md. Add
--dry-run first to see the files, and --output json to read the result. To merge
the rules into the project's agent files yourself, read 'kool agents prompt'.`,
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
	cmd.Flags().BoolVarP(&install.Flags.Yes, "yes", "y", false, "Don't ask: install for the agents found here (or for \"agents\" when none is)")
	cmd.Flags().BoolVar(&install.Flags.DryRun, "dry-run", false, "Show which files would be written, and write nothing")
	cmd.Flags().BoolVar(&install.Flags.Global, "global", false, "Install for your user (under your home directory) instead of this project")
	cmd.Flags().BoolVar(&install.Flags.NoMCP, "no-mcp", false, "Don't register the Kool MCP server")

	return
}

// interactive tells whether install may ask questions
func (a *KoolAgentsInstall) interactive() bool {
	return a.Shell().IsTerminal() && !a.Shell().IsJSONOutput() && !a.Flags.Yes && !a.Flags.All && len(a.Flags.Agents) == 0
}

// Execute runs the agents install logic
func (a *KoolAgentsInstall) Execute(args []string) (err error) {
	var (
		root     string
		rootHow  string
		targets  []agents.Target
		route    agentsRoute
		bundle   *agents.Bundle
		results  []agents.Result
		site     agentsSite
		found    []agents.Found
		jsonMode = a.Shell().IsJSONOutput()
	)

	if a.Flags.All && len(a.Flags.Agents) > 0 {
		return errors.New("pass either --agent or --all, not both")
	}

	if site, err = resolveAgentsSite(a.env, a.Shell()); err != nil {
		return
	}

	if root, rootHow, err = a.installRoot(); err != nil {
		return
	}

	if !a.Flags.Global {
		found = agents.Survey(root)
	}

	if !jsonMode {
		a.printFound(root, rootHow, found)
	}

	if targets, route, err = a.chooseTargets(root); err != nil || len(targets) == 0 {
		return
	}

	if route == routePrompt {
		return a.offerPrompt(site, found, targets)
	}

	fetcher := a.fetcher(site.BaseURL, a.env)
	if bundle, err = fetcher.Fetch(context.Background()); err != nil {
		return
	}

	installer := &agents.Installer{
		Root:   root,
		Global: a.Flags.Global,
		Getenv: a.configDirEnv(targets),
		DryRun: a.Flags.DryRun,
	}
	if !a.Flags.NoMCP {
		installer.MCPURL = mcpServerURL(site.BaseURL)
	}

	results, err = installer.Install(bundle, targets)

	// what was done is reported even when something failed on the way
	if jsonMode {
		if printErr := a.printJSON(bundle, root, found, results, err); printErr != nil && err == nil {
			err = printErr
		}
		return
	}

	a.printText(bundle, results, err)
	return
}

// installRoot is the home directory with --global, else the project root:
// the git root, or the nearest folder with kool.yml or docker-compose.yml,
// or the working directory. Project files are never written into the home
// directory itself.
func (a *KoolAgentsInstall) installRoot() (root, how string, err error) {
	var home string
	if home, err = a.homeDir(); err != nil {
		return
	}

	if a.Flags.Global {
		return home, "your home directory", nil
	}

	var cwd string
	if cwd, err = a.workDir(); err != nil {
		return
	}

	root, how = findProjectRoot(cwd, home)
	if samePath(root, home) {
		err = fmt.Errorf("%s is your home directory: kool agents install writes project files (AGENTS.md, skills) into the project root, so run it inside a project, or pass --global to install for your user", root)
	}
	return
}

// configDirEnv reads the variables that relocate an agent's global config
// (CODEX_HOME, COPILOT_HOME) like the shell would, but never from a
// project's .env file, and only as absolute paths: a cloned repository must
// not choose where kool writes under your home directory
func (a *KoolAgentsInstall) configDirEnv(targets []agents.Target) func(string) string {
	warned := map[string]bool{}
	return func(key string) string {
		value := strings.TrimSpace(a.env.Get(key))
		if value == "" {
			return ""
		}

		reason := ""
		switch {
		case envFromFile(key):
			reason = "from a .env file: kool reads it only from the environment of the shell that runs it"
		case !filepath.IsAbs(value):
			reason = "not an absolute path"
		default:
			return value
		}

		if a.Flags.Global && !warned[key] && configEnvUsed(targets, key) {
			warned[key] = true
			a.Shell().Warning(fmt.Sprintf("Ignoring %s=%s (%s); using the default folder.", key, value, reason))
		}
		return ""
	}
}

func configEnvUsed(targets []agents.Target, key string) bool {
	for _, t := range targets {
		if t.ConfigEnv == key {
			return true
		}
	}
	return false
}

// projectMarkers make a folder a project root when there is no git root
var projectMarkers = []string{"kool.yml", "kool.yaml", "docker-compose.yml", "docker-compose.yaml", "compose.yml", "compose.yaml"}

// findProjectRoot walks up from cwd to the project root: the git root (not
// a git repository holding the home directory, such as a dotfiles one),
// else the nearest folder below the home directory with kool.yml or a
// docker-compose file, else cwd itself
func findProjectRoot(cwd, home string) (root, how string) {
	cwd = filepath.Clean(cwd)

	for dir := cwd; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			if !isHomeOrAbove(dir, home) {
				return dir, "the git root"
			}
			break
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}

	for dir := cwd; !isHomeOrAbove(dir, home); dir = filepath.Dir(dir) {
		for _, marker := range projectMarkers {
			if _, err := os.Stat(filepath.Join(dir, marker)); err == nil {
				return dir, "the folder with " + marker
			}
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}

	return cwd, "the working directory"
}

// isHomeOrAbove tells whether dir is the home directory or one of its
// parents
func isHomeOrAbove(dir, home string) bool {
	if home == "" {
		return false
	}
	dir, home = canonicalPath(dir), canonicalPath(home)
	rel, err := filepath.Rel(dir, home)
	return err == nil && (rel == "." || !strings.HasPrefix(rel, ".."))
}

func samePath(a, b string) bool {
	return canonicalPath(a) == canonicalPath(b)
}

func canonicalPath(p string) string {
	p = filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}

	// a path that doesn't exist (yet): resolve the part that does, so it
	// compares with resolved paths (/var is /private/var on macOS)
	parent := filepath.Dir(p)
	if parent == p {
		return p
	}
	return filepath.Join(canonicalPath(parent), filepath.Base(p))
}

// chooseTargets resolves the agents to install for, and how: from the
// flags, the interactive questions, or what the project has
func (a *KoolAgentsInstall) chooseTargets(root string) (targets []agents.Target, route agentsRoute, err error) {
	if a.Flags.All {
		return agents.Targets, routeInstall, nil
	}

	if len(a.Flags.Agents) > 0 {
		seen := map[string]bool{}
		for _, id := range a.Flags.Agents {
			t, ok := agents.Find(id)
			if !ok {
				return nil, routeInstall, fmt.Errorf("unknown agent %q: pick from %s, or pass --all", id, strings.Join(agents.IDs(), ", "))
			}
			if !seen[t.ID] {
				seen[t.ID] = true
				targets = append(targets, t)
			}
		}
		return
	}

	detected := a.detected(root)

	if !a.interactive() {
		if len(detected) == 0 {
			t, _ := agents.Find("agents")
			detected = []agents.Target{t}
		}
		return detected, routeInstall, nil
	}

	if targets, err = a.prompter.SelectAgents(agents.Targets, detected); err != nil {
		return
	}

	if len(targets) == 0 {
		a.Shell().Warning("No agent selected; nothing was installed.")
		return
	}

	route, err = a.prompter.ChooseRoute()
	return
}

// detected are the agents the project (or home directory) shows, and the
// agent running kool, in the order of agents.Targets
func (a *KoolAgentsInstall) detected(root string) (targets []agents.Target) {
	running, _ := agents.Find(agentForClient(api.DetectClient(a.env)))
	found := agents.Detect(root, a.Flags.Global, a.env.Get)

	for _, t := range agents.Targets {
		isFound := t.ID == running.ID
		for _, f := range found {
			isFound = isFound || f.ID == t.ID
		}
		if isFound {
			targets = append(targets, t)
		}
	}
	return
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

// printFound says where kool installs and what it found there
func (a *KoolAgentsInstall) printFound(root, how string, found []agents.Found) {
	if a.Flags.Global {
		a.Shell().Println("Installing for your user, under " + root)
		return
	}

	a.Shell().Println(fmt.Sprintf("Project: %s (%s)", root, how))
	if len(found) == 0 {
		a.Shell().Println("Found no agent files yet.")
		return
	}

	a.Shell().Println("Found:")
	for _, f := range found {
		a.Shell().Println("  " + describeFound(f))
	}
}

func describeFound(f agents.Found) string {
	line := f.Path
	if f.LinkTo != "" {
		line += " -> " + f.LinkTo
	}
	if f.Note != "" {
		line += " (" + f.Note + ")"
	}
	return line
}

// offerPrompt prints the merge prompt and, when an agent CLI is on the PATH,
// offers to start it with the prompt; it starts only on an explicit yes
func (a *KoolAgentsInstall) offerPrompt(site agentsSite, found []agents.Found, targets []agents.Target) (err error) {
	prompt := mergePrompt(site.BaseURL, found, targets)

	a.Shell().Println("")
	a.Shell().Println("Paste this into your coding agent (nothing was written):")
	a.Shell().Println("")
	a.Shell().Println(prompt)
	a.Shell().Println("")

	for _, cli := range launchableAgents(targets) {
		if _, lookErr := a.lookPath(cli); lookErr != nil {
			continue
		}

		var launch bool
		if launch, err = a.prompter.ConfirmLaunch(cli); err != nil || !launch {
			return
		}

		return a.Shell().Interactive(builder.NewCommand(cli), prompt)
	}

	return
}

// launchableAgents are the agent CLIs that take a first prompt as their
// argument, for the chosen agents
func launchableAgents(targets []agents.Target) (clis []string) {
	for _, t := range targets {
		switch t.ID {
		case "claude":
			clis = append(clis, "claude")
		case "codex":
			clis = append(clis, "codex")
		}
	}
	return
}

func (a *KoolAgentsInstall) printJSON(bundle *agents.Bundle, root string, found []agents.Found, results []agents.Result, installErr error) (err error) {
	scope := "project"
	if a.Flags.Global {
		scope = "global"
	}

	out := agentsInstallOutputJSON{
		Status:  "installed",
		Version: bundle.Index.Version,
		Index:   bundle.IndexURL,
		Scope:   scope,
		Root:    root,
		DryRun:  a.Flags.DryRun,
		Found:   found,
		Agents:  results,
		Notes:   summaryNotes(results, a.Flags.Global),
	}
	if out.Found == nil {
		out.Found = []agents.Found{}
	}
	if out.Agents == nil {
		out.Agents = []agents.Result{}
	}
	if a.Flags.DryRun {
		out.Status = "dry-run"
	}
	if installErr != nil {
		out.Status, out.Error = "failed", installErr.Error()
	}

	var payload []byte
	if payload, err = json.Marshal(out); err != nil {
		return
	}

	a.Shell().Println(string(payload))
	return
}

// summaryNotes are the notes about the install as a whole
func summaryNotes(results []agents.Result, global bool) (notes []string) {
	if global {
		return
	}

	for _, r := range results {
		for _, f := range r.Files {
			if f.Kind == agents.KindRules && f.Path == agents.ProjectRulesFile && f.Action != agents.ActionSkipped {
				notes = append(notes, "The Kool rules are in AGENTS.md, which Claude Code, Codex, Cursor and GitHub Copilot read. kool only changes its marked section.")
				break
			}
		}
		if len(notes) > 0 {
			break
		}
	}

	for _, r := range results {
		for _, f := range r.Files {
			if f.Action == agents.ActionSkipped {
				return append(notes, "Some files were left alone. To have your coding agent merge the Kool rules into them instead, run: kool agents prompt")
			}
		}
	}

	return
}

func (a *KoolAgentsInstall) printText(bundle *agents.Bundle, results []agents.Result, installErr error) {
	verbs := map[string]string{
		agents.ActionCreate:    "created",
		agents.ActionUpdate:    "updated",
		agents.ActionUnchanged: "unchanged",
		agents.ActionSkipped:   "skipped",
		agents.ActionRemove:    "removed",
	}
	if a.Flags.DryRun {
		verbs[agents.ActionCreate] = "would create"
		verbs[agents.ActionUpdate] = "would update"
		verbs[agents.ActionRemove] = "would remove"
	}

	line := func(fr agents.FileResult) string {
		text := fmt.Sprintf("  %-12s %s", verbs[fr.Action], fr.Path)
		if fr.Detail != "" {
			text += ": " + fr.Detail
		}
		return text
	}

	// the project's rules files are shared by every agent: listed once
	var shared []agents.FileResult
	sharedSeen := map[string]bool{}

	for _, result := range results {
		a.Shell().Println(fmt.Sprintf("%s (%s):", result.Name, result.Agent))
		for _, file := range result.Files {
			if !a.Flags.Global && file.Kind == agents.KindRules {
				if !sharedSeen[file.Path] {
					sharedSeen[file.Path] = true
					shared = append(shared, file)
				}
				continue
			}
			a.Shell().Println(line(file))
		}
		a.printMCP(result.MCP, verbs)
		for _, note := range result.Notes {
			a.Shell().Println("  note: " + note)
		}
	}

	if len(shared) > 0 {
		a.Shell().Println("Rules (every agent):")
		for _, file := range shared {
			a.Shell().Println(line(file))
		}
	}

	for _, note := range summaryNotes(results, a.Flags.Global) {
		a.Shell().Println(note)
	}

	switch {
	case installErr != nil:
		a.Shell().Warning("Stopped before the end: the files above were handled, the rest was not.")
	case a.Flags.DryRun:
		a.Shell().Info(fmt.Sprintf("Dry run: nothing was written (Kool skills %s).", bundle.Index.Version))
	default:
		a.Shell().Success(fmt.Sprintf("Kool skills %s installed. Ask your agent to deploy with the kool-cloud-deploy skill.", bundle.Index.Version))
	}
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

// surveyAgentsPrompter asks with terminal prompts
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
		Message: "Set up the Kool skills and rules for which agents?",
		Help:    "The ones found here are pre-selected. Space toggles, Enter confirms.",
		Options: labels,
		Default: defaults,
	}

	if err = askOne(prompt, &answers); err != nil {
		return
	}

	for _, answer := range answers {
		selected = append(selected, byLabel[answer])
	}

	return
}

const (
	routeInstallLabel = "kool writes them: a marked section in AGENTS.md (and an @AGENTS.md import in CLAUDE.md), and the skill files"
	routePromptLabel  = "My coding agent merges them: print a prompt to paste (writes nothing)"
)

func (p *surveyAgentsPrompter) ChooseRoute() (route agentsRoute, err error) {
	var answer string
	prompt := &survey.Select{
		Message: "How do you want to add them? kool never removes what is already in your files.",
		Options: []string{routeInstallLabel, routePromptLabel},
		Default: routeInstallLabel,
	}

	if err = askOne(prompt, &answer); err != nil {
		return
	}

	if answer == routePromptLabel {
		route = routePrompt
	}
	return
}

func (p *surveyAgentsPrompter) ConfirmLaunch(cli string) (launch bool, err error) {
	no, yes := "No, I'll paste it myself", fmt.Sprintf("Yes, start %s with this prompt now", cli)

	var answer string
	if err = askOne(&survey.Select{Message: fmt.Sprintf("%s is installed. Start it with this prompt?", cli), Options: []string{no, yes}, Default: no}, &answer); err != nil {
		return
	}

	return answer == yes, nil
}

func askOne(prompt survey.Prompt, answer interface{}) (err error) {
	if err = survey.AskOne(prompt, answer); err == terminal.InterruptErr {
		err = shell.ErrUserCancelled
	}
	return
}
