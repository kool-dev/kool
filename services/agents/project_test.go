package agents

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, name, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func actions(results []FileResult) (out []string) {
	for _, r := range results {
		out = append(out, r.Path+":"+r.Action)
	}
	return
}

func assertActions(t *testing.T, results []FileResult, want ...string) {
	t.Helper()
	if got := strings.Join(actions(results), " "); got != strings.Join(want, " ") {
		t.Errorf("expected %v, got %v", want, got)
	}
}

// claudePointerFor is the section kool appends to a CLAUDE.md
func claudePointerFor(importPath string) string {
	return "<!-- kool:begin (written by kool: Claude Code reads AGENTS.md through this import) -->\n" + importPath + "\n<!-- kool:end -->\n"
}

func TestWriteProjectRulesFreshProject(t *testing.T) {
	dir := t.TempDir()

	results, notes, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	// AGENTS.md only: no agent-specific file is created
	assertActions(t, results, "AGENTS.md:create")
	if len(notes) != 0 {
		t.Errorf("no Claude Code here, no note expected: %v", notes)
	}

	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != testRules {
		t.Errorf("unexpected AGENTS.md:\n%s", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Errorf("CLAUDE.md must not be created: %v", err)
	}

	// a second run changes nothing
	results, _, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:unchanged")
}

func TestWriteProjectRulesKeepsUserContent(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), "# My project\n\nRun the tests with make test.\n")
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "# Claude\n\nBe brief.\n")

	results, _, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:update", "CLAUDE.md:update")
	if !strings.Contains(results[0].Detail, "appended") || !strings.Contains(results[1].Detail, "@AGENTS.md import appended") {
		t.Errorf("expected the details to say what was done: %+v", results)
	}

	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != "# My project\n\nRun the tests with make test.\n\n"+testRules {
		t.Errorf("rules not appended after the user's content:\n%s", got)
	}
	// the pointer, not the rules: Claude Code reads them from AGENTS.md
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "# Claude\n\nBe brief.\n\n"+claudePointerFor("@AGENTS.md") {
		t.Errorf("pointer not appended after the user's content:\n%s", got)
	}

	// an existing section is kept as it is, even when the binary's rules
	// differ: they may be older than what kool agents install downloaded
	existing := "# My project\n\n" + strings.Replace(testRules, "rules v1", "rules v9", 1) + "\n## Mine, after\n"
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), existing)
	if results, _, err = WriteProjectRules(dir, []byte(testRules)); err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:unchanged", "CLAUDE.md:unchanged")
	if !strings.Contains(results[0].Detail, "already has a Kool section, kept as it is") {
		t.Errorf("the detail must say the section was kept, not that it is up to date: %q", results[0].Detail)
	}
	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != existing {
		t.Errorf("existing section changed:\n%s", got)
	}
}

func TestWriteProjectRulesClaudeAlreadyPointed(t *testing.T) {
	for name, content := range map[string]string{
		"an import line":   "# Claude\n\n@AGENTS.md\n",
		"an inline import": "Read @./AGENTS.md first.\n",
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), content)

			results, _, err := WriteProjectRules(dir, []byte(testRules))
			if err != nil {
				t.Fatal(err)
			}
			assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:unchanged")
			if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != content {
				t.Errorf("CLAUDE.md changed:\n%s", got)
			}
		})
	}

	// mentions that are not imports still get the pointer
	for _, content := range []string{
		"See AGENTS.md and @AGENTS.mdx.\n",
		"Example:\n\n```\n@AGENTS.md\n```\n",
		"Write `@AGENTS.md` to import it.\n",
		"<!-- @AGENTS.md -->\n",
		"Read @../AGENTS.md\n",
	} {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), content)
		results, _, err := WriteProjectRules(dir, []byte(testRules))
		if err != nil {
			t.Fatal(err)
		}
		assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:update")
		if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); !strings.HasPrefix(got, content) {
			t.Errorf("the user's CLAUDE.md content must be kept:\n%s", got)
		}
	}
}

func TestWriteProjectRulesClaudeDirectory(t *testing.T) {
	// .claude/CLAUDE.md gets the import relative to it
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, ".claude/CLAUDE.md"), "# Mine\n")

	results, _, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", ".claude/CLAUDE.md:update")
	if got := readFile(t, filepath.Join(dir, ".claude/CLAUDE.md")); got != "# Mine\n\n"+claudePointerFor("@../AGENTS.md") {
		t.Errorf("unexpected .claude/CLAUDE.md:\n%s", got)
	}

	// a .claude folder without any CLAUDE.md: nothing created, a note says why
	dir = t.TempDir()
	if err = os.Mkdir(filepath.Join(dir, ".claude"), 0o755); err != nil {
		t.Fatal(err)
	}
	results, notes, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create")
	if len(notes) != 1 || !strings.Contains(notes[0], "reads AGENTS.md directly") {
		t.Errorf("expected a note on Claude Code reading AGENTS.md: %v", notes)
	}
	if _, err := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Error("CLAUDE.md must not be created")
	}
}

func TestWriteProjectRulesSymlinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "AGENTS.md")
	writeTestFile(t, secret, "not mine to change\n")

	// AGENTS.md as a link is left alone (reported, not an error), and so
	// is CLAUDE.md
	dir := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "# Claude\n")
	results, _, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:skipped", "CLAUDE.md:skipped")
	if !strings.Contains(results[0].Detail, "is a symbolic link") {
		t.Errorf("expected the reason: %+v", results[0])
	}
	if got := readFile(t, secret); got != "not mine to change\n" {
		t.Errorf("wrote through the link: %s", got)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "# Claude\n" {
		t.Errorf("CLAUDE.md changed after AGENTS.md was left alone: %s", got)
	}

	// CLAUDE.md linked to AGENTS.md (a common setup): AGENTS.md covers it
	dir = t.TempDir()
	if err := os.Symlink("AGENTS.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	results, _, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:unchanged")
	if target, _ := os.Readlink(filepath.Join(dir, "CLAUDE.md")); target != "AGENTS.md" {
		t.Errorf("the link must be kept, got %q", target)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != testRules {
		t.Errorf("CLAUDE.md should read the rules through its link:\n%s", got)
	}

	// CLAUDE.md linked elsewhere is left alone, with the reason
	dir = t.TempDir()
	if err := os.Symlink(filepath.Join(outside, "AGENTS.md"), filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	results, _, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:skipped")
	if got := readFile(t, secret); got != "not mine to change\n" {
		t.Errorf("wrote through the link: %s", got)
	}

	// AGENTS.md linked to CLAUDE.md: no import of itself
	dir = t.TempDir()
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "# Shared\n")
	if err := os.Symlink("CLAUDE.md", filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	results, _, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:skipped", "CLAUDE.md:skipped")
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "# Shared\n" {
		t.Errorf("CLAUDE.md changed: %s", got)
	}
}

func TestWriteProjectRulesBrokenSection(t *testing.T) {
	dir := t.TempDir()
	broken := "# Mine\n<!-- kool:begin -->\nno end marker\n"
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), broken)

	results, _, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:skipped")
	if !strings.Contains(results[0].Detail, "marker without") {
		t.Errorf("expected the reason: %+v", results[0])
	}
	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != broken {
		t.Errorf("AGENTS.md changed: %s", got)
	}

	if _, _, err := WriteProjectRules(t.TempDir(), []byte("no markers")); err == nil {
		t.Error("rules without markers must be refused")
	}

	// a broken CLAUDE.md section is left alone; AGENTS.md still gets the rules
	dir = t.TempDir()
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "<!-- kool:begin -->\nno end marker\n")
	results, _, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:skipped")
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "<!-- kool:begin -->\nno end marker\n" {
		t.Errorf("CLAUDE.md changed: %s", got)
	}
}

func TestWriteProjectRulesReadOnly(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes read-only files")
	}

	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), "# Locked\n")
	if err := os.Chmod(filepath.Join(dir, "AGENTS.md"), 0o444); err != nil {
		t.Fatal(err)
	}

	results, _, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:skipped")
	if !strings.Contains(results[0].Detail, "read-only") {
		t.Errorf("expected the reason: %+v", results[0])
	}
	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != "# Locked\n" {
		t.Errorf("a read-only file was replaced: %s", got)
	}
}

func TestEmbeddedRules(t *testing.T) {
	defer SetSource(source)

	SetSource(nil)
	if _, err := EmbeddedRules(); err == nil {
		t.Error("expected an error without a source")
	}

	SetSource(os.DirFS("../..").(fs.ReadFileFS))
	rules, err := EmbeddedRules()
	if err != nil {
		t.Fatal(err)
	}
	if string(rules) != readFile(t, "../../"+RulesSourcePath) {
		t.Error("EmbeddedRules did not return the repository's rules")
	}
}
