package commands

import (
	"context"
	"encoding/json"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"os"
	"path/filepath"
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
		func(environment.EnvStorage) agentsFetcher { return fetcher },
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

func TestAgentsBaseURL(t *testing.T) {
	env := environment.NewFakeEnvStorage()
	if got := agentsBaseURL(env); got != "https://kool.dev" {
		t.Errorf("default: %s", got)
	}

	env.Set("KOOL_API_URL", "https://staging.example.com/api/")
	if got := agentsBaseURL(env); got != "https://staging.example.com" {
		t.Errorf("from KOOL_API_URL: %s", got)
	}

	env.Set("KOOL_AGENTS_URL", "http://localhost:8080")
	if got := agentsBaseURL(env); got != "http://localhost:8080" {
		t.Errorf("from KOOL_AGENTS_URL: %s", got)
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
