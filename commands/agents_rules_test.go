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
	notes   []string
	err     error
}

func (f *fakeAgentRules) write(dir string) ([]agents.FileResult, []string, error) {
	f.dirs = append(f.dirs, dir)
	return f.results, f.notes, f.err
}

func TestWriteProjectAgentRulesOutput(t *testing.T) {
	sh := &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{results: []agents.FileResult{
		{Path: "AGENTS.md", Action: agents.ActionUpdate, Detail: "Kool section appended; the rest of the file is kept"},
		{Path: "CLAUDE.md", Action: agents.ActionUpdate, Detail: "@AGENTS.md import appended"},
	}}).write)
	if len(sh.OutLines) != 1 || sh.OutLines[0] != "Kool rules for coding agents: AGENTS.md updated: Kool section appended; the rest of the file is kept; CLAUDE.md updated: @AGENTS.md import appended. "+
		"Claude Code, Codex, Cursor and GitHub Copilot read AGENTS.md; kool only changes its marked section. Skip with --no-agents-md." {
		t.Errorf("unexpected output: %v", sh.OutLines)
	}

	// an existing section left alone says so, not that it is up to date
	sh = &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{results: []agents.FileResult{
		{Path: "AGENTS.md", Action: agents.ActionUnchanged, Detail: "already has a Kool section, kept as it is (kool agents install updates it)"},
	}, notes: []string{"no CLAUDE.md here"}}).write)
	out := strings.Join(sh.OutLines, "\n")
	if !strings.Contains(out, "AGENTS.md unchanged: already has a Kool section, kept as it is") || strings.Contains(out, "up to date") || !strings.Contains(out, "Note: no CLAUDE.md here.") {
		t.Errorf("unexpected output: %v", sh.OutLines)
	}

	// a file left alone: the reason, and the agent route
	sh = &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{results: []agents.FileResult{
		{Path: "AGENTS.md", Action: agents.ActionSkipped, Detail: "read-only"},
	}}).write)
	if !strings.Contains(strings.Join(sh.OutLines, "\n"), "AGENTS.md left alone (read-only)") || !strings.Contains(strings.Join(sh.WarningLines, "\n"), "kool agents prompt") {
		t.Errorf("unexpected output: %v / %v", sh.OutLines, sh.WarningLines)
	}

	// a failure warns, and the command carries on
	sh = &shell.FakeShell{}
	writeProjectAgentRules(sh, "/project", (&fakeAgentRules{err: errors.New("no embedded rules")}).write)
	if !sh.CalledWarning || !strings.Contains(fmt.Sprint(sh.WarningOutput...), "no embedded rules") {
		t.Errorf("expected a warning, got %v", sh.WarningOutput)
	}
}

func TestWriteEmbeddedAgentRules(t *testing.T) {
	agents.SetSource(os.DirFS("..").(fs.ReadFileFS))
	defer agents.SetSource(nil)

	// a fresh project: AGENTS.md only
	dir := t.TempDir()
	results, _, err := writeEmbeddedAgentRules(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(results) != 1 || results[0].Path != "AGENTS.md" || results[0].Action != agents.ActionCreate {
		t.Errorf("unexpected results: %+v", results)
	}

	want, _ := os.ReadFile("../" + agents.RulesSourcePath)
	if got, _ := os.ReadFile(filepath.Join(dir, "AGENTS.md")); string(got) != string(want) {
		t.Errorf("AGENTS.md is not the embedded rules:\n%s", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Error("CLAUDE.md must not be created")
	}

	// a project that uses Claude Code: its CLAUDE.md imports AGENTS.md
	dir = t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte("# Mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, err = writeEmbeddedAgentRules(dir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(dir, "CLAUDE.md")); !strings.HasPrefix(string(got), "# Mine\n\n") || !strings.Contains(string(got), "\n@AGENTS.md\n") {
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
		if out := strings.Join(f.shell.(*shell.FakeShell).OutLines, "\n"); !strings.Contains(out, "Kool rules for coding agents: AGENTS.md created") {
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
