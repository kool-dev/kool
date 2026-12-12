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

func TestWriteProjectRulesFreshProject(t *testing.T) {
	dir := t.TempDir()

	results, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:create")

	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != testRules {
		t.Errorf("unexpected AGENTS.md:\n%s", got)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != claudePointer || !importsAgentsMD.MatchString(got) {
		t.Errorf("unexpected CLAUDE.md:\n%s", got)
	}

	// a second run changes nothing
	results, err = WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:unchanged", "CLAUDE.md:unchanged")
}

func TestWriteProjectRulesKeepsUserContent(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), "# My project\n\nRun the tests with make test.\n")
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "# Claude\n\nBe brief.\n")

	results, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:update", "CLAUDE.md:update")

	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != "# My project\n\nRun the tests with make test.\n\n"+testRules {
		t.Errorf("rules not appended after the user's content:\n%s", got)
	}
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != "# Claude\n\nBe brief.\n\n"+claudePointer {
		t.Errorf("pointer not appended after the user's content:\n%s", got)
	}

	// an existing section is kept as it is, even when the binary's rules
	// differ: they may be older than what kool agents install downloaded
	existing := "# My project\n\n" + strings.Replace(testRules, "rules v1", "rules v9", 1) + "\n## Mine, after\n"
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), existing)
	if results, err = WriteProjectRules(dir, []byte(testRules)); err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:unchanged", "CLAUDE.md:unchanged")
	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != existing {
		t.Errorf("existing section changed:\n%s", got)
	}
}

func TestWriteProjectRulesClaudeAlreadyPointed(t *testing.T) {
	for name, content := range map[string]string{
		"an import line":                     "# Claude\n\n@AGENTS.md\n",
		"an inline import":                   "Read @./AGENTS.md first.\n",
		"the rules from kool agents install": "# Claude\n\n" + testRules,
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), content)

			results, err := WriteProjectRules(dir, []byte(testRules))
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
	} {
		dir := t.TempDir()
		writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), content)
		results, err := WriteProjectRules(dir, []byte(testRules))
		if err != nil {
			t.Fatal(err)
		}
		assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:update")
	}
}

func TestWriteProjectRulesSymlinks(t *testing.T) {
	outside := t.TempDir()
	secret := filepath.Join(outside, "AGENTS.md")
	writeTestFile(t, secret, "not mine to change\n")

	// AGENTS.md as a link is refused, and CLAUDE.md is left alone
	dir := t.TempDir()
	if err := os.Symlink(secret, filepath.Join(dir, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := WriteProjectRules(dir, []byte(testRules)); err == nil || !strings.Contains(err.Error(), "is a symbolic link") {
		t.Errorf("expected a symlink error, got %v", err)
	}
	if got := readFile(t, secret); got != "not mine to change\n" {
		t.Errorf("wrote through the link: %s", got)
	}
	if _, err := os.Lstat(filepath.Join(dir, "CLAUDE.md")); !os.IsNotExist(err) {
		t.Errorf("CLAUDE.md written after a refused AGENTS.md: %v", err)
	}

	// CLAUDE.md linked to AGENTS.md (a common setup) is skipped
	dir = t.TempDir()
	if err := os.Symlink("AGENTS.md", filepath.Join(dir, "CLAUDE.md")); err != nil {
		t.Fatal(err)
	}
	results, err := WriteProjectRules(dir, []byte(testRules))
	if err != nil {
		t.Fatal(err)
	}
	assertActions(t, results, "AGENTS.md:create", "CLAUDE.md:skipped")
	if got := readFile(t, filepath.Join(dir, "CLAUDE.md")); got != testRules {
		t.Errorf("CLAUDE.md should still read the rules through its link:\n%s", got)
	}
}

func TestWriteProjectRulesRefusesBrokenSection(t *testing.T) {
	dir := t.TempDir()
	broken := "# Mine\n<!-- kool:begin -->\nno end marker\n"
	writeTestFile(t, filepath.Join(dir, "AGENTS.md"), broken)

	if _, err := WriteProjectRules(dir, []byte(testRules)); err == nil || !strings.Contains(err.Error(), "marker without") {
		t.Errorf("expected a broken section error, got %v", err)
	}
	if got := readFile(t, filepath.Join(dir, "AGENTS.md")); got != broken {
		t.Errorf("AGENTS.md changed: %s", got)
	}

	if _, err := WriteProjectRules(t.TempDir(), []byte("no markers")); err == nil {
		t.Error("rules without markers must be refused")
	}
}

func TestWriteProjectRulesBrokenClaudeWritesNothing(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "CLAUDE.md"), "<!-- kool:begin -->\nno end marker\n")

	if _, err := WriteProjectRules(dir, []byte(testRules)); err == nil || !strings.Contains(err.Error(), "CLAUDE.md has a") {
		t.Errorf("expected a broken CLAUDE.md error, got %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "AGENTS.md")); !os.IsNotExist(err) {
		t.Errorf("AGENTS.md written although CLAUDE.md is broken: %v", err)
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
