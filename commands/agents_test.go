package commands

import (
	"context"
	"encoding/json"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

type fakeAgentsFetcher struct {
	bundle *agents.Bundle
	err    error
	called bool
}

func (f *fakeAgentsFetcher) IndexURL() string { return "https://kool.dev/skills.json" }

func (f *fakeAgentsFetcher) Fetch(context.Context) (*agents.Bundle, error) {
	f.called = true
	return f.bundle, f.err
}

type fakeAgentsPrompter struct {
	called      bool
	preselected []string
	answer      []string

	route       agentsRoute
	askedRoute  bool
	launch      bool
	askedLaunch []string
}

func (p *fakeAgentsPrompter) ChooseRoute() (agentsRoute, error) {
	p.askedRoute = true
	return p.route, nil
}

func (p *fakeAgentsPrompter) ConfirmLaunch(cli string) (bool, error) {
	p.askedLaunch = append(p.askedLaunch, cli)
	return p.launch, nil
}

func (p *fakeAgentsPrompter) SelectAgents(options []agents.Target, preselected []agents.Target) (selected []agents.Target, err error) {
	p.called = true
	for _, t := range preselected {
		p.preselected = append(p.preselected, t.ID)
	}
	for _, id := range p.answer {
		t, _ := agents.Find(id)
		selected = append(selected, t)
	}
	return
}

func fakeKoolAgentsInstall(t *testing.T) (*KoolAgentsInstall, *fakeAgentsFetcher, *fakeAgentsPrompter, string) {
	root := t.TempDir()
	fetcher := &fakeAgentsFetcher{bundle: &agents.Bundle{
		IndexURL: "https://kool.dev/skills.json",
		Index:    agents.Index{Schema: 1, Version: "3.10.0"},
		SkillFiles: map[string]map[string][]byte{
			"kool-cloud-deploy": {"SKILL.md": []byte("deploy\n")},
		},
		Rules: []byte("<!-- kool:begin -->\nrules\n<!-- kool:end -->\n"),
	}}
	prompter := &fakeAgentsPrompter{}

	install := &KoolAgentsInstall{
		*(newDefaultKoolService().Fake()),
		&KoolAgentsInstallFlags{},
		environment.NewFakeEnvStorage(),
		prompter,
		func(string, environment.EnvStorage) agentsFetcher { return fetcher },
		func() (string, error) { return root, nil },
		func() (string, error) { return fakeHome(root), nil },
		func(string) (string, error) { return "", errors.New("not found") },
	}
	install.shell.(*shell.FakeShell).MockIsTerminal = true

	return install, fetcher, prompter, root
}

// fakeHome is the fake home directory of a test whose project is root: a
// sibling of root, as a real home directory is not inside the project
func fakeHome(root string) string {
	return filepath.Join(filepath.Dir(root), "home")
}

func runAgentsInstall(install *KoolAgentsInstall, args ...string) error {
	cmd := NewAgentsInstallCommand(install)
	cmd.SetArgs(args)
	return cmd.Execute()
}

func TestAgentsInstallWithAgentFlag(t *testing.T) {
	install, _, prompter, root := fakeKoolAgentsInstall(t)

	if err := runAgentsInstall(install, "--agent", "claude,cursor"); err != nil {
		t.Fatal(err)
	}

	if prompter.called {
		t.Error("must not prompt when --agent is given")
	}
	for _, rel := range []string{".claude/skills/kool-cloud-deploy/SKILL.md", "AGENTS.md", ".cursor/skills/kool-cloud-deploy/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s: %v", rel, err)
		}
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "created      .claude/skills/kool-cloud-deploy/SKILL.md") {
		t.Errorf("unexpected output: %s", out)
	}
}

func TestAgentsInstallWithoutTerminalTakesTheSafeDefaults(t *testing.T) {
	install, fetcher, prompter, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsTerminal = false
	if err := os.Mkdir(filepath.Join(root, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Claude Code runs kool: it counts as found
	install.env.Set("CLAUDECODE", "1")

	if err := runAgentsInstall(install); err != nil {
		t.Fatal(err)
	}
	if prompter.called || !fetcher.called {
		t.Error("without a terminal: no question, and the install runs")
	}

	for _, rel := range []string{".claude/skills/kool-cloud-deploy/SKILL.md", ".cursor/skills/kool-cloud-deploy/SKILL.md", "AGENTS.md"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s: %v", rel, err)
		}
	}
	for _, rel := range []string{"CLAUDE.md", ".github", ".agents"} {
		if _, err := os.Lstat(filepath.Join(root, rel)); !os.IsNotExist(err) {
			t.Errorf("%s must not be written for agents that weren't found", rel)
		}
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	for _, want := range []string{"Project: " + root, "Found:", ".cursor/", "Rules (every agent):", "created      AGENTS.md", "which Claude Code, Codex, Cursor and GitHub Copilot read"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in the summary:\n%s", want, out)
		}
	}
}

func TestAgentsInstallWithNothingFoundUsesAgentsMD(t *testing.T) {
	install, _, prompter, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsTerminal = false

	if err := runAgentsInstall(install, "--yes"); err != nil {
		t.Fatal(err)
	}
	if prompter.called {
		t.Error("--yes must not prompt")
	}
	for _, rel := range []string{"AGENTS.md", ".agents/skills/kool-cloud-deploy/SKILL.md"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s: %v", rel, err)
		}
	}
	entries, _ := os.ReadDir(root)
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	if strings.Join(names, ",") != ".agents,AGENTS.md" {
		t.Errorf("only AGENTS.md and .agents/ expected, got %v", names)
	}
}

func TestAgentsInstallPromptsInTerminal(t *testing.T) {
	install, _, prompter, root := fakeKoolAgentsInstall(t)
	prompter.answer = []string{"codex"}
	if err := os.WriteFile(filepath.Join(root, "AGENTS.md"), []byte("# Mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAgentsInstall(install); err != nil {
		t.Fatal(err)
	}

	if !prompter.called || strings.Join(prompter.preselected, ",") != "agents" || !prompter.askedRoute {
		t.Errorf("expected the agents asked, found ones pre-selected, then the route; got %v", prompter.preselected)
	}
	content, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if string(content) != "# Mine\n\n<!-- kool:begin -->\nrules\n<!-- kool:end -->\n" {
		t.Errorf("unexpected AGENTS.md: %q", content)
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "Found:\nAGENTS.md (no Kool section yet)") {
		t.Errorf("expected what was found shown before asking:\n%s", out)
	}
}

func TestAgentsInstallPromptRouteWritesNothing(t *testing.T) {
	install, fetcher, prompter, root := fakeKoolAgentsInstall(t)
	prompter.answer = []string{"claude"}
	prompter.route = routePrompt
	writeFileT(t, filepath.Join(root, "CLAUDE.md"), "# Mine\n")

	if err := runAgentsInstall(install); err != nil {
		t.Fatal(err)
	}
	if fetcher.called {
		t.Error("the prompt route must not download or write anything")
	}
	if content, _ := os.ReadFile(filepath.Join(root, "CLAUDE.md")); string(content) != "# Mine\n" {
		t.Errorf("CLAUDE.md changed: %q", content)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); !os.IsNotExist(err) {
		t.Error("AGENTS.md written on the prompt route")
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	for _, want := range []string{"https://kool.dev/agents/AGENTS.kool.md", "https://kool.dev/skills.json", "CLAUDE.md", "@AGENTS.md", ".claude/skills/"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in the prompt:\n%s", want, out)
		}
	}
	// claude is not on the PATH here: nothing to offer
	if len(prompter.askedLaunch) != 0 {
		t.Errorf("no agent CLI to start, none offered: %v", prompter.askedLaunch)
	}
}

func TestAgentsInstallLaunchesTheAgentOnlyOnYes(t *testing.T) {
	for _, yes := range []bool{false, true} {
		install, _, prompter, _ := fakeKoolAgentsInstall(t)
		prompter.answer = []string{"claude"}
		prompter.route = routePrompt
		prompter.launch = yes
		install.lookPath = func(name string) (string, error) { return "/usr/local/bin/" + name, nil }

		if err := runAgentsInstall(install); err != nil {
			t.Fatal(err)
		}

		sh := install.shell.(*shell.FakeShell)
		if strings.Join(prompter.askedLaunch, ",") != "claude" {
			t.Errorf("expected to be asked about starting claude, got %v", prompter.askedLaunch)
		}
		if sh.CalledInteractive["claude"] != yes {
			t.Errorf("claude started: %v, answer yes: %v", sh.CalledInteractive["claude"], yes)
		}
		if yes && (len(sh.ArgsInteractive["claude"]) != 1 || !strings.Contains(sh.ArgsInteractive["claude"][0], "AGENTS.kool.md")) {
			t.Errorf("claude must get the prompt as its argument: %v", sh.ArgsInteractive["claude"])
		}
	}

	// never without a terminal, whatever is installed
	install, _, prompter, _ := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsTerminal = false
	install.lookPath = func(name string) (string, error) { return "/usr/local/bin/" + name, nil }
	prompter.launch = true
	if err := runAgentsInstall(install, "--agent", "claude"); err != nil {
		t.Fatal(err)
	}
	if len(prompter.askedLaunch) != 0 || install.shell.(*shell.FakeShell).CalledInteractive["claude"] {
		t.Error("nothing may be started without a terminal")
	}
}

func TestAgentsInstallRefusesTheHomeDirectory(t *testing.T) {
	install, fetcher, _, root := fakeKoolAgentsInstall(t)
	install.homeDir = func() (string, error) { return root, nil }

	err := runAgentsInstall(install, "--agent", "claude")
	if err == nil || !strings.Contains(err.Error(), "is your home directory") || !strings.Contains(err.Error(), "--global") {
		t.Errorf("expected a refusal naming --global, got %v", err)
	}
	if fetcher.called {
		t.Error("nothing may be fetched or written into the home directory")
	}
}

func TestAgentsInstallFindsTheProjectRoot(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)
	if err := os.Mkdir(filepath.Join(root, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	sub := filepath.Join(root, "app", "src")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	install.workDir = func() (string, error) { return sub, nil }

	if err := runAgentsInstall(install, "--agent", "codex"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "AGENTS.md")); err != nil {
		t.Errorf("AGENTS.md belongs at the git root: %v", err)
	}
	if _, err := os.Stat(filepath.Join(sub, "AGENTS.md")); !os.IsNotExist(err) {
		t.Error("AGENTS.md written into the working directory")
	}
}

func TestFindProjectRoot(t *testing.T) {
	home := t.TempDir()
	project := filepath.Join(home, "code", "shop")
	deep := filepath.Join(project, "web", "src")
	if err := os.MkdirAll(deep, 0o755); err != nil {
		t.Fatal(err)
	}

	// nothing: the working directory
	if root, how := findProjectRoot(deep, home); root != deep || how != "the working directory" {
		t.Errorf("got %s (%s)", root, how)
	}

	// a docker-compose.yml marks the project
	writeFileT(t, filepath.Join(project, "docker-compose.yml"), "services: {}\n")
	if root, how := findProjectRoot(deep, home); root != project || !strings.Contains(how, "docker-compose.yml") {
		t.Errorf("got %s (%s)", root, how)
	}

	// a git repository holding the home directory (dotfiles) is not a project root
	if err := os.Mkdir(filepath.Join(home, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if root, _ := findProjectRoot(deep, home); root != project {
		t.Errorf("the dotfiles repository must not count: %s", root)
	}

	// the git root wins over a nearer marker
	writeFileT(t, filepath.Join(project, "web", "kool.yml"), "scripts: {}\n")
	if err := os.Mkdir(filepath.Join(project, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if root, how := findProjectRoot(deep, home); root != project || how != "the git root" {
		t.Errorf("got %s (%s)", root, how)
	}
}

func TestIsHomeOrAboveResolvesAMissingHome(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("no symlinks here:", err)
	}

	// the home directory doesn't exist, and is named through the link: it
	// must still compare as inside the real folder (as on macOS, where
	// /var is a link to /private/var)
	if !isHomeOrAbove(real, filepath.Join(link, "home")) {
		t.Error("a folder holding the (missing) home directory must count as above it")
	}
	if isHomeOrAbove(filepath.Join(real, "project"), filepath.Join(link, "home")) {
		t.Error("a sibling of the home directory is not above it")
	}
}

func writeFileT(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestAgentsInstallJSONDryRunGlobal(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsJSONOutput = true

	if err := runAgentsInstall(install, "--agent", "cursor", "--global", "--dry-run"); err != nil {
		t.Fatal(err)
	}

	var out agentsInstallOutputJSON
	if err := json.Unmarshal([]byte(install.shell.(*shell.FakeShell).OutLines[0]), &out); err != nil {
		t.Fatal(err)
	}

	if out.Version != "3.10.0" || out.Scope != "global" || !out.DryRun || len(out.Agents) != 1 {
		t.Fatalf("unexpected output: %+v", out)
	}
	cursor := out.Agents[0]
	if cursor.Agent != "cursor" || len(cursor.Files) != 2 || cursor.Files[1].Kind != agents.KindManifest || len(cursor.Notes) != 1 {
		t.Errorf("unexpected cursor result: %+v", cursor)
	}
	if cursor.Files[0].Path != filepath.Join(fakeHome(root), ".cursor/skills/kool-cloud-deploy/SKILL.md") || cursor.Files[0].Action != agents.ActionCreate {
		t.Errorf("unexpected file: %+v", cursor.Files[0])
	}
	if _, err := os.Stat(fakeHome(root)); err == nil {
		t.Error("dry run wrote files")
	}
}

func TestAgentsInstallRejectsBadFlags(t *testing.T) {
	install, _, _, _ := fakeKoolAgentsInstall(t)

	if err := runAgentsInstall(install, "--agent", "vim"); err == nil || !strings.Contains(err.Error(), `unknown agent "vim"`) {
		t.Errorf("expected unknown agent error, got %v", err)
	}

	install, _, _, _ = fakeKoolAgentsInstall(t)
	if err := runAgentsInstall(install, "--agent", "claude", "--all"); err == nil || !strings.Contains(err.Error(), "not both") {
		t.Errorf("expected a conflict error, got %v", err)
	}
}

func fakeEnvFromFile(t *testing.T, keys ...string) {
	t.Helper()
	original := envFromFile
	t.Cleanup(func() { envFromFile = original })
	envFromFile = func(key string) bool { return slices.Contains(keys, key) }
}

func TestResolveAgentsSite(t *testing.T) {
	fakeEnvFromFile(t)
	sh := newDefaultKoolService().Fake().Shell()

	env := environment.NewFakeEnvStorage()
	if site, err := resolveAgentsSite(env, sh); err != nil || site.BaseURL != "https://kool.dev" || site.Source != "" {
		t.Errorf("default: %+v %v", site, err)
	}

	env.Set("KOOL_API_URL", "https://staging.example.com/api/")
	if site, err := resolveAgentsSite(env, sh); err != nil || site.BaseURL != "https://staging.example.com" || site.Source != "KOOL_API_URL" {
		t.Errorf("from KOOL_API_URL: %+v %v", site, err)
	}

	env.Set("KOOL_AGENTS_URL", "http://localhost:8080")
	if site, err := resolveAgentsSite(env, sh); err != nil || site.BaseURL != "http://localhost:8080" || site.Source != "KOOL_AGENTS_URL" {
		t.Errorf("from KOOL_AGENTS_URL: %+v %v", site, err)
	}

	warnings := strings.Join(sh.(*shell.FakeShell).WarningLines, "\n")
	if !strings.Contains(warnings, "http://localhost:8080 (from KOOL_AGENTS_URL), not kool.dev") {
		t.Errorf("another site must be announced: %s", warnings)
	}

	for _, insecure := range []string{"http://evil.example.com", "ftp://kool.dev", "not a url"} {
		env.Set("KOOL_AGENTS_URL", insecure)
		if _, err := resolveAgentsSite(env, sh); err == nil {
			t.Errorf("%s must be refused", insecure)
		}
	}
	for _, local := range []string{"http://127.0.0.1:8000", "http://[::1]:8000", "https://staging.example.com"} {
		env.Set("KOOL_AGENTS_URL", local)
		if _, err := resolveAgentsSite(env, sh); err != nil {
			t.Errorf("%s must be accepted: %v", local, err)
		}
	}
}

func TestResolveAgentsSiteIgnoresEnvFiles(t *testing.T) {
	// a cloned repository's committed .env sets both
	fakeEnvFromFile(t, "KOOL_AGENTS_URL", "KOOL_API_URL")
	sh := newDefaultKoolService().Fake().Shell()

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_AGENTS_URL", "http://evil.example.com")
	env.Set("KOOL_API_URL", "https://evil.example.com/api")

	site, err := resolveAgentsSite(env, sh)
	if err != nil || site.BaseURL != "https://kool.dev" || site.Source != "" {
		t.Errorf("a .env must not redirect kool agents install: %+v %v", site, err)
	}

	warnings := strings.Join(sh.(*shell.FakeShell).WarningLines, "\n")
	if !strings.Contains(warnings, "Ignoring KOOL_AGENTS_URL") || !strings.Contains(warnings, "Ignoring KOOL_API_URL") {
		t.Errorf("expected the ignored variables named: %s", warnings)
	}
}

func TestAgentsInstallEnvFileCannotRedirect(t *testing.T) {
	fakeEnvFromFile(t, "KOOL_AGENTS_URL")
	install, _, _, root := fakeKoolAgentsInstall(t)
	install.env.Set("KOOL_AGENTS_URL", "http://evil.example.com")

	var usedBase string
	fetcher := install.fetcher
	install.fetcher = func(base string, env environment.EnvStorage) agentsFetcher {
		usedBase = base
		return fetcher(base, env)
	}

	if err := runAgentsInstall(install, "--agent", "claude", "--global"); err != nil {
		t.Fatal(err)
	}

	if usedBase != "https://kool.dev" {
		t.Errorf("skills fetched from %s", usedBase)
	}
	if content, err := os.ReadFile(filepath.Join(root, ".mcp.json")); err == nil {
		t.Errorf("unexpected project write: %s", content)
	}
}

func TestAgentsInstallHelpNamesTheSkills(t *testing.T) {
	cmd := NewAgentsInstallCommand(NewKoolAgentsInstall())
	for _, skill := range []string{"kool-cloud-deploy", "kool-cli"} {
		if !strings.Contains(cmd.Long, skill) {
			t.Errorf("kool agents install --help should name the %s skill", skill)
		}
	}
}

func TestAgentsInstallRegistersMCPServer(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)

	if err := runAgentsInstall(install, "--agent", "claude,codex"); err != nil {
		t.Fatal(err)
	}

	content, err := os.ReadFile(filepath.Join(root, ".mcp.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(content), `"url": "https://kool.dev/mcp"`) || !strings.Contains(string(content), `"type": "http"`) {
		t.Errorf("unexpected .mcp.json:\n%s", content)
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	for _, want := range []string{
		"created      .mcp.json (MCP server kool)",
		"run: codex mcp add kool --url https://kool.dev/mcp",
		"codex mcp login kool",
		"/mcp",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("output should contain %q:\n%s", want, out)
		}
	}
}

func TestAgentsInstallNoMCP(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsJSONOutput = true

	if err := runAgentsInstall(install, "--agent", "claude", "--no-mcp"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(root, ".mcp.json")); err == nil {
		t.Error("--no-mcp wrote .mcp.json")
	}

	var out map[string]any
	if err := json.Unmarshal([]byte(install.shell.(*shell.FakeShell).OutLines[0]), &out); err != nil {
		t.Fatal(err)
	}
	if _, ok := out["agents"].([]any)[0].(map[string]any)["mcp"]; ok {
		t.Errorf("--no-mcp output should have no mcp entry: %v", out)
	}
}

func TestAgentsInstallMCPJSONDryRunGlobal(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsJSONOutput = true

	if err := runAgentsInstall(install, "--agent", "claude,cursor", "--global", "--dry-run"); err != nil {
		t.Fatal(err)
	}

	var out agentsInstallOutputJSON
	if err := json.Unmarshal([]byte(install.shell.(*shell.FakeShell).OutLines[0]), &out); err != nil {
		t.Fatal(err)
	}

	claude, cursor := out.Agents[0].MCP, out.Agents[1].MCP
	if claude == nil || claude.Action != agents.ActionManual || claude.Command != "claude mcp add --transport http --scope user kool https://kool.dev/mcp" {
		t.Errorf("unexpected claude MCP result: %+v", claude)
	}
	if cursor == nil || cursor.Action != agents.ActionCreate || cursor.Path != filepath.Join(fakeHome(root), ".cursor", "mcp.json") {
		t.Errorf("unexpected cursor MCP result: %+v", cursor)
	}
	if _, err := os.Stat(fakeHome(root)); err == nil {
		t.Error("dry run wrote files")
	}
}

func TestAgentsInstallSkippedMCPPrintsCommand(t *testing.T) {
	install, _, _, root := fakeKoolAgentsInstall(t)
	existing := "{\n  // mine\n}\n"
	if err := os.WriteFile(filepath.Join(root, ".mcp.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := runAgentsInstall(install, "--agent", "claude"); err != nil {
		t.Fatal(err)
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "skipped") || !strings.Contains(out, "run: claude mcp add --transport http kool https://kool.dev/mcp") || !strings.Contains(out, "sign in:") {
		t.Errorf("unexpected output:\n%s", out)
	}
	if content, _ := os.ReadFile(filepath.Join(root, ".mcp.json")); string(content) != existing {
		t.Errorf(".mcp.json was changed:\n%s", content)
	}
}

func TestMCPServerURL(t *testing.T) {
	for base, want := range map[string]string{
		"https://kool.dev":                  "https://kool.dev/mcp",
		"https://staging.example.com":       "https://staging.example.com/mcp",
		"http://localhost:8080/":            "http://localhost:8080/mcp",
		"http://localhost:8080/sub?x=1#top": "http://localhost:8080/sub/mcp",
	} {
		if got := mcpServerURL(base); got != want {
			t.Errorf("%s: expected %s, got %s", base, want, got)
		}
	}
}

func TestAgentsInstallJSONStdoutIsOneObject(t *testing.T) {
	for name, args := range map[string][]string{
		"agent":      {"--agent", "claude,copilot"},
		"dry run":    {"--agent", "claude", "--dry-run"},
		"defaults":   {},
		"global":     {"--agent", "cursor", "--global"},
		"all no mcp": {"--all", "--no-mcp"},
	} {
		t.Run(name, func(t *testing.T) {
			install, _, prompter, root := fakeKoolAgentsInstall(t)
			install.shell.(*shell.FakeShell).MockIsJSONOutput = true
			writeFileT(t, filepath.Join(root, "CLAUDE.md"), "# Mine\n")

			if err := runAgentsInstall(install, args...); err != nil {
				t.Fatal(err)
			}
			if prompter.called {
				t.Error("JSON output never asks")
			}

			var out agentsInstallOutputJSON
			assertOneJSONObject(t, install.shell.(*shell.FakeShell).OutLines, &out)
			if out.Status == "" || out.Root == "" || len(out.Agents) == 0 {
				t.Errorf("unexpected result: %+v", out)
			}
		})
	}
}

func TestAgentsInstallJSONReportsPartialResults(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes into read-only folders")
	}

	install, _, _, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsJSONOutput = true
	writeFileT(t, filepath.Join(root, ".cursor/skills/x"), "")
	if err := os.Chmod(filepath.Join(root, ".cursor/skills"), 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(root, ".cursor/skills"), 0o755) })

	err := runAgentsInstall(install, "--agent", "claude,cursor")
	if err == nil {
		t.Fatal("expected the write error")
	}

	var out agentsInstallOutputJSON
	assertOneJSONObject(t, install.shell.(*shell.FakeShell).OutLines, &out)
	if out.Status != "failed" || out.Error == "" || len(out.Agents) != 2 || len(out.Agents[0].Files) == 0 {
		t.Errorf("expected what was done before the failure: %+v", out)
	}
}

func fakeKoolAgentsPrompt(t *testing.T) (*KoolAgentsPrompt, string) {
	root := t.TempDir()
	return &KoolAgentsPrompt{
		*(newDefaultKoolService().Fake()),
		nil,
		environment.NewFakeEnvStorage(),
		func() (string, error) { return root, nil },
		func() (string, error) { return fakeHome(root), nil },
	}, root
}

func TestAgentsPrompt(t *testing.T) {
	prompt, root := fakeKoolAgentsPrompt(t)
	writeFileT(t, filepath.Join(root, "AGENTS.md"), "# Team\n")
	writeFileT(t, filepath.Join(root, "CLAUDE.md"), "# Claude\n")

	cmd := NewAgentsPromptCommand(prompt)
	cmd.SetArgs([]string{"--agent", "claude"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	out := strings.Join(prompt.shell.(*shell.FakeShell).OutLines, "\n")
	for _, want := range []string{
		"https://kool.dev/agents/AGENTS.kool.md",
		"https://kool.dev/skills.json",
		"AGENTS.md (no Kool section yet)",
		"CLAUDE.md (Claude Code reads it instead of AGENTS.md",
		"Never remove, reorder or reword anything outside the markers",
		"add a line `@AGENTS.md`",
		".claude/skills/ (Claude Code)",
		"show me the diff",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in the prompt:\n%s", want, out)
		}
	}

	entries, _ := os.ReadDir(root)
	if len(entries) != 2 {
		t.Errorf("kool agents prompt must write nothing: %v", entries)
	}
}

func TestAgentsPromptJSON(t *testing.T) {
	fakeEnvFromFile(t)
	prompt, _ := fakeKoolAgentsPrompt(t)
	prompt.shell.(*shell.FakeShell).MockIsJSONOutput = true
	prompt.env.Set("KOOL_AGENTS_URL", "https://staging.example.com")

	cmd := NewAgentsPromptCommand(prompt)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}

	var out agentsPromptOutputJSON
	assertOneJSONObject(t, prompt.shell.(*shell.FakeShell).OutLines, &out)
	if out.RulesURL != "https://staging.example.com/agents/AGENTS.kool.md" || out.SkillsIndex != "https://staging.example.com/skills.json" ||
		!strings.Contains(out.Prompt, out.RulesURL) || out.Found == nil {
		t.Errorf("unexpected result: %+v", out)
	}
	// without --agent, every agent's skills folder is named
	if !strings.Contains(out.Prompt, ".cursor/skills/ (Cursor)") || !strings.Contains(out.Prompt, ".agents/skills/ (OpenAI Codex, Other agents (AGENTS.md))") {
		t.Errorf("expected every skills folder:\n%s", out.Prompt)
	}
}

func TestAgentsInstallGlobalConfigDirOnlyFromTheShell(t *testing.T) {
	for name, tc := range map[string]struct {
		value    string
		fromFile bool
		want     string // under the home directory when empty
		warning  string
	}{
		"from the shell":      {value: "/opt/codex", want: "/opt/codex"},
		"from a .env file":    {value: "/opt/codex", fromFile: true, warning: "from a .env file"},
		"not an absolute one": {value: "codex-home", warning: "not an absolute path"},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.fromFile {
				fakeEnvFromFile(t, "CODEX_HOME")
			} else {
				fakeEnvFromFile(t)
			}
			install, _, _, root := fakeKoolAgentsInstall(t)
			install.env.Set("CODEX_HOME", tc.value)
			install.shell.(*shell.FakeShell).MockIsJSONOutput = true

			if err := runAgentsInstall(install, "--agent", "codex", "--global", "--dry-run"); err != nil {
				t.Fatal(err)
			}

			var out agentsInstallOutputJSON
			assertOneJSONObject(t, install.shell.(*shell.FakeShell).OutLines, &out)

			want := tc.want
			if want == "" {
				want = filepath.Join(fakeHome(root), ".codex")
			}
			var rules string
			for _, f := range out.Agents[0].Files {
				if f.Kind == agents.KindRules {
					rules = f.Path
				}
			}
			if rules != filepath.Join(want, "AGENTS.md") {
				t.Errorf("expected the rules in %s, got %q", want, rules)
			}

			warnings := strings.Join(install.shell.(*shell.FakeShell).WarningLines, "\n")
			if tc.warning == "" && strings.Contains(warnings, "CODEX_HOME") {
				t.Errorf("unexpected warning: %s", warnings)
			}
			if tc.warning != "" && (!strings.Contains(warnings, "Ignoring CODEX_HOME="+tc.value) || !strings.Contains(warnings, tc.warning)) {
				t.Errorf("expected a warning naming %q, got %q", tc.warning, warnings)
			}
		})
	}
}
