package commands

import (
	"errors"
	"fmt"
	"io/fs"
	"kool-dev/kool/core/presets"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeAgentRules records where the rules would be written
type fakeAgentRules struct {
	dirs    []string
	results []agents.FileResult
	err     error
}

func (f *fakeAgentRules) write(dir string) ([]agents.FileResult, error) {
	f.dirs = append(f.dirs, dir)
	return f.results, f.err
}

func TestWriteProjectAgentRulesOutput(t *testing.T) {
	sh := &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{results: []agents.FileResult{
		{Path: "AGENTS.md", Action: agents.ActionUpdate},
		{Path: "CLAUDE.md", Action: agents.ActionCreate},
	}}).write)
	if len(sh.OutLines) != 1 || sh.OutLines[0] != "Wrote the Kool rules for coding agents: AGENTS.md (updated), CLAUDE.md (created). Skip with --no-agents-md." {
		t.Errorf("unexpected output: %v", sh.OutLines)
	}

	sh = &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{results: []agents.FileResult{
		{Path: "AGENTS.md", Action: agents.ActionUnchanged},
		{Path: "CLAUDE.md", Action: agents.ActionSkipped},
	}}).write)
	if len(sh.OutLines) != 1 || !strings.Contains(sh.OutLines[0], "up to date") {
		t.Errorf("unexpected output: %v", sh.OutLines)
	}

	// a failure warns, and the command carries on
	sh = &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{err: errors.New("AGENTS.md is a symbolic link")}).write)
	if !sh.CalledWarning || !strings.Contains(fmt.Sprint(sh.WarningOutput...), "AGENTS.md is a symbolic link") {
		t.Errorf("expected a warning, got %v", sh.WarningOutput)
	}
}

func TestWriteEmbeddedAgentRules(t *testing.T) {
	agents.SetSource(os.DirFS("..").(fs.ReadFileFS))
	defer agents.SetSource(nil)

	dir := t.TempDir()
	results, err := writeEmbeddedAgentRules(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 2 || results[0].Action != agents.ActionCreate || results[1].Action != agents.ActionCreate {
		t.Errorf("unexpected results: %+v", results)
	}

	want, _ := os.ReadFile("../" + agents.RulesSourcePath)
	if got, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md")); string(got) != string(want) {
		t.Errorf("AGENTS.md is not the embedded rules:\n%s", got)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "CLAUDE.md")); !strings.Contains(string(got), "\n@AGENTS.md\n") {
		t.Errorf("CLAUDE.md does not import AGENTS.md:\n%s", got)
	}
}

func TestCreateWritesAgentRules(t *testing.T) {
	cwd, _ := os.Getwd()
	defer func() { _ = os.Chdir(cwd) }()

	for _, skip := range []bool{false, true} {
		f := newFakeKoolCreate()
		f.parser.(*presets.FakeParser).MockExists = true
		rules := &fakeAgentRules{results: []agents.FileResult{{Path: "AGENTS.md", Action: agents.ActionCreate}}}
		f.agentRules = rules.write

		dest := filepath.Join(t.TempDir(), "my-app")
		if err := os.Mkdir(dest, 0o755); err != nil {
			t.Fatal(err)
		}

		args := []string{"laravel", dest}
		if skip {
			args = append(args, "--no-agents-md")
		}
		cmd := NewCreateCommand(f)
		cmd.SetArgs(args)
		if err := cmd.Execute(); err != nil {
			t.Fatalf("unexpected error: %v", err)
		}

		if skip {
			if len(rules.dirs) != 0 {
				t.Errorf("--no-agents-md still wrote the rules into %v", rules.dirs)
			}
			continue
		}

		if len(rules.dirs) != 1 || rules.dirs[0] != dest {
			t.Errorf("expected the rules written into %s, got %v", dest, rules.dirs)
		}
		if out := strings.Join(f.shell.(*shell.FakeShell).OutLines, "\n"); !strings.Contains(out, "Wrote the Kool rules for coding agents: AGENTS.md (created)") {
			t.Errorf("missing the rules line in:\n%s", out)
		}
	}
}

func TestCreateFailingAgentRulesOnlyWarns(t *testing.T) {
	cwd, _ := os.Getwd()
	defer func() { _ = os.Chdir(cwd) }()

	f := newFakeKoolCreate()
	f.parser.(*presets.FakeParser).MockExists = true
	f.agentRules = (&fakeAgentRules{err: errors.New("boom")}).write

	dest := filepath.Join(t.TempDir(), "my-app")
	if err := os.Mkdir(dest, 0o755); err != nil {
		t.Fatal(err)
	}

	cmd := NewCreateCommand(f)
	cmd.SetArgs([]string{"laravel", dest})
	if err := cmd.Execute(); err != nil {
		t.Fatalf("a rules failure must not fail kool create: %v", err)
	}
	if !f.shell.(*shell.FakeShell).CalledWarning || !f.shell.(*shell.FakeShell).CalledSuccess {
		t.Error("expected a warning and the success message")
	}
}
