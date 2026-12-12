package commands

import (
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/setup"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func newFakeKoolCloudSetup(t *testing.T, dir string, rules *fakeAgentRules) *KoolCloudSetup {
	t.Helper()
	t.Setenv("COMPOSE_FILE", "")

	if err := os.WriteFile(filepath.Join(dir, "docker-compose.yml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	env := environment.NewFakeEnvStorage()
	env.Set("PWD", dir)

	s := &KoolCloudSetup{
		*(newDefaultKoolService().Fake()),
		setup.NewDefaultCloudSetupParser(dir),
		&shell.FakePromptSelect{MockConfirm: map[string]bool{"Do you want to deploy the service container '%s'?": true}},
		env,
		false,
		rules.write,
	}
	s.shell.(*shell.FakeShell).MockIsTerminal = true
	return s
}

func TestCloudSetupWritesAgentRules(t *testing.T) {
	dir := t.TempDir()
	rules := &fakeAgentRules{results: []agents.FileResult{{Path: "AGENTS.md", Action: agents.ActionCreate}}}
	s := newFakeKoolCloudSetup(t, dir, rules)

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if _, err := os.Stat(filepath.Join(dir, "kool.cloud.yml")); err != nil {
		t.Errorf("kool.cloud.yml not written: %v", err)
	}
	if len(rules.dirs) != 1 || rules.dirs[0] != dir {
		t.Errorf("expected the rules written into %s, got %v", dir, rules.dirs)
	}
	if out := strings.Join(s.shell.(*shell.FakeShell).OutLines, "\n"); !strings.Contains(out, "Wrote the Kool rules for coding agents: AGENTS.md (created)") {
		t.Errorf("missing the rules line in:\n%s", out)
	}
}

func TestCloudSetupUsesWorkingDirectoryAtRunTime(t *testing.T) {
	// the default setup builds its parser in Execute, from PWD as the root
	// command left it (-w), not as it was when the command was registered
	dir := t.TempDir()
	rules := &fakeAgentRules{}
	s := newFakeKoolCloudSetup(t, dir, rules)
	s.setupParser = nil
	s.env.Set("PWD", t.TempDir())
	if err := os.WriteFile(filepath.Join(s.env.Get("PWD"), "docker-compose.yml"), []byte("services:\n  app:\n    image: nginx:alpine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if _, err := os.Stat(filepath.Join(s.env.Get("PWD"), "kool.cloud.yml")); err != nil {
		t.Errorf("kool.cloud.yml not written to PWD: %v", err)
	}
	if len(rules.dirs) != 1 || rules.dirs[0] != s.env.Get("PWD") {
		t.Errorf("expected the rules in %s, got %v", s.env.Get("PWD"), rules.dirs)
	}
}

func TestCloudSetupNoAgentsMD(t *testing.T) {
	dir := t.TempDir()
	rules := &fakeAgentRules{}
	s := newFakeKoolCloudSetup(t, dir, rules)

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{"--no-agents-md"})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(rules.dirs) != 0 {
		t.Errorf("--no-agents-md still wrote the rules into %v", rules.dirs)
	}
}

func TestCloudSetupWritesNoRulesWhenItStops(t *testing.T) {
	// an existing kool.cloud.yml stops setup before it writes anything
	dir := t.TempDir()
	rules := &fakeAgentRules{}
	s := newFakeKoolCloudSetup(t, dir, rules)
	if err := os.WriteFile(filepath.Join(dir, "kool.cloud.yml"), []byte("services: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	cmd := NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err == nil {
		t.Error("expected an error for an existing kool.cloud.yml")
	}

	// and so does a missing terminal
	dir = t.TempDir()
	s = newFakeKoolCloudSetup(t, dir, rules)
	s.shell.(*shell.FakeShell).MockIsTerminal = false
	cmd = NewSetupCommand(s)
	cmd.SetArgs([]string{})
	if err := cmd.Execute(); err == nil || !strings.Contains(err.Error(), "non-interactive") {
		t.Errorf("expected the non-interactive error, got %v", err)
	} else if !strings.Contains(err.Error(), cloud.DeploySkillURL) {
		t.Errorf("the non-interactive error should point at the deploy skill, got %v", err)
	}

	if len(rules.dirs) != 0 {
		t.Errorf("rules written although setup stopped: %v", rules.dirs)
	}
}
