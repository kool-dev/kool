package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"regexp"
)

// Files the Kool rules for a project go into
const (
	// ProjectRulesFile holds the rules, between the kool markers. Claude
	// Code, Codex, Cursor and GitHub Copilot all read it.
	ProjectRulesFile = "AGENTS.md"
	// ClaudeRulesFile, when the project has one, gets an import of
	// ProjectRulesFile: Claude Code reads AGENTS.md only when there is no
	// CLAUDE.md
	ClaudeRulesFile = "CLAUDE.md"
)

// ClaudeID is the target ID of Claude Code
const ClaudeID = "claude"

// RulesSourcePath is where the rules live in the kool repository; the same
// file is embedded in the binary, so the rules match the kool version
const RulesSourcePath = "templates/agents/AGENTS.kool.md"

// notImports are the parts of a Markdown file where Claude Code does not
// evaluate imports: fenced code blocks, code spans and HTML comments
var notImports = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~|`[^`\n]*`|<!--.*?-->")

// importsAgentsMD tells whether a CLAUDE.md imports AGENTS.md with
// importPath (@AGENTS.md from the project root, @../AGENTS.md from .claude/),
// as Claude Code reads imports: not in code or comments
func importsAgentsMD(content []byte, importPath string) bool {
	forms := regexp.QuoteMeta(importPath)
	if importPath == "@"+ProjectRulesFile {
		forms = `@(\./)?` + regexp.QuoteMeta(ProjectRulesFile)
	}

	return regexp.MustCompile(`(?m)(^|\s)` + forms + `(\s|$)`).Match(notImports.ReplaceAll(content, []byte(" ")))
}

// ImportsAgentsMD tells whether a project's CLAUDE.md imports AGENTS.md
func ImportsAgentsMD(content []byte) bool {
	return importsAgentsMD(content, "@"+ProjectRulesFile)
}

var source fs.ReadFileFS

// SetSource informs the package of the files embedded in the binary
func SetSource(src fs.ReadFileFS) {
	source = src
}

// EmbeddedRules returns the rules this kool binary ships with
func EmbeddedRules() (rules []byte, err error) {
	if source == nil {
		err = errors.New("this kool binary has no embedded agent rules")
		return
	}

	if rules, err = source.ReadFile(RulesSourcePath); err != nil {
		return
	}

	if !HasMarkers(rules) {
		err = fmt.Errorf("the embedded %s has no %s ... %s markers", RulesSourcePath, beginMarker, endMarker)
	}

	return
}

// WriteProjectRules adds rules to dir's AGENTS.md, between the kool markers
// (appended after the user's content), for kool create and kool cloud
// setup. A file that already has a Kool section is left as it is, whatever
// its version: these rules come from the binary, which may be older than
// the ones kool agents install downloaded, and updating them is that
// command's job. When Claude Code is used in the project (CLAUDE.md or
// .claude/), an existing CLAUDE.md gets a marked @AGENTS.md import; none is
// created. Files kool must not change (links, read-only files, a broken
// Kool section) are skipped and reported with the reason, and the notes
// tell what the user may want to do.
func WriteProjectRules(dir string, rules []byte) (results []FileResult, notes []string, err error) {
	if !HasMarkers(rules) {
		err = fmt.Errorf("the rules have no %s ... %s markers", beginMarker, endMarker)
		return
	}

	claude := false
	for _, t := range Detect(dir, false, nil) {
		claude = claude || t.ID == ClaudeID
	}

	in := &Installer{Root: dir}
	return in.projectRules(rules, KeepSection, claude)
}
