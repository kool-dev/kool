package commands

import (
	"context"
	"encoding/json"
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
		func() (string, error) { return filepath.Join(root, "home"), nil },
	}

	return install, fetcher, prompter, root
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
	for _, rel := range []string{".claude/skills/kool-cloud-deploy/SKILL.md", "CLAUDE.md", ".cursor/skills/kool-cloud-deploy/SKILL.md", ".cursor/rules/kool.mdc"} {
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			t.Errorf("expected %s: %v", rel, err)
		}
	}

	out := strings.Join(install.shell.(*shell.FakeShell).OutLines, "\n")
	if !strings.Contains(out, "created      .claude/skills/kool-cloud-deploy/SKILL.md") {
		t.Errorf("unexpected output: %s", out)
	}
}

func TestAgentsInstallWithoutTerminalFailsWithOptions(t *testing.T) {
	install, fetcher, prompter, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsTerminal = false
	install.env.Set("CLAUDECODE", "1")
	if err := os.Mkdir(filepath.Join(root, ".cursor"), 0o755); err != nil {
		t.Fatal(err)
	}

	err := runAgentsInstall(install)
	if err == nil {
		t.Fatal("expected an error without a terminal")
	}

	for _, expected := range []string{"--agent", "claude, cursor, codex, copilot, agents", "--all", "--yes", "(found: cursor)", "--agent claude"} {
		if !strings.Contains(err.Error(), expected) {
			t.Errorf("expected %q in %q", expected, err.Error())
		}
	}
	if prompter.called || fetcher.called {
		t.Error("must neither prompt nor fetch without a choice")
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

	if !prompter.called || strings.Join(prompter.preselected, ",") != "agents" {
		t.Errorf("expected a prompt with the found agents pre-selected, got %v", prompter.preselected)
	}
	content, _ := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if string(content) != "# Mine\n\n<!-- kool:begin -->\nrules\n<!-- kool:end -->\n" {
		t.Errorf("unexpected AGENTS.md: %q", content)
	}
}

func TestAgentsInstallYesUsesDetected(t *testing.T) {
	install, _, prompter, root := fakeKoolAgentsInstall(t)
	install.shell.(*shell.FakeShell).MockIsTerminal = false

	if err := runAgentsInstall(install, "--yes"); err == nil || !strings.Contains(err.Error(), "no coding agent found") {
		t.Fatalf("expected an error with nothing to detect, got %v", err)
	}

	if err := os.Mkdir(filepath.Join(root, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := runAgentsInstall(install, "--yes"); err != nil {
		t.Fatal(err)
	}
	if prompter.called {
		t.Error("--yes must not prompt")
	}
	if _, err := os.Stat(filepath.Join(root, ".claude/skills/kool-cloud-deploy/SKILL.md")); err != nil {
		t.Error(err)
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
	if cursor.Agent != "cursor" || len(cursor.Files) != 1 || len(cursor.Notes) != 1 {
		t.Errorf("unexpected cursor result: %+v", cursor)
	}
	if cursor.Files[0].Path != filepath.Join(root, "home", ".cursor/skills/kool-cloud-deploy/SKILL.md") || cursor.Files[0].Action != agents.ActionCreate {
		t.Errorf("unexpected file: %+v", cursor.Files[0])
	}
	if _, err := os.Stat(filepath.Join(root, "home")); err == nil {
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
	if cursor == nil || cursor.Action != agents.ActionCreate || cursor.Path != filepath.Join(root, "home", ".cursor", "mcp.json") {
		t.Errorf("unexpected cursor MCP result: %+v", cursor)
	}
	if _, err := os.Stat(filepath.Join(root, "home")); err == nil {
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
