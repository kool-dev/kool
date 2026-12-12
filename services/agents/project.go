package agents

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
)

// Files kool create and kool cloud setup write the rules into
const (
	// ProjectRulesFile holds the rules, between the kool markers
	ProjectRulesFile = "AGENTS.md"
	// ClaudeRulesFile gets a pointer to ProjectRulesFile, since Claude Code
	// reads CLAUDE.md and not AGENTS.md
	ClaudeRulesFile = "CLAUDE.md"
)

// ActionSkipped reports a file that was left alone on purpose
const ActionSkipped = "skipped"

// RulesSourcePath is where the rules live in the kool repository; the same
// file is embedded in the binary, so the rules match the kool version
const RulesSourcePath = "templates/agents/AGENTS.kool.md"

// claudePointer is the CLAUDE.md section that imports AGENTS.md (Claude
// Code's @path import). kool agents install --agent claude replaces it with
// the rules themselves, and the rules are then read once either way.
const claudePointer = beginMarker + " (written by kool; edits between these markers are replaced on update) -->\n" +
	"@" + ProjectRulesFile + "\n" +
	endMarker + "\n"

// importsAgentsMD matches a Claude Code import of the project's AGENTS.md
var importsAgentsMD = regexp.MustCompile(`(?m)(^|\s)@(\./)?AGENTS\.md(\s|$)`)

// notImports are the parts of a Markdown file where Claude Code does not
// evaluate imports: fenced code blocks, code spans and HTML comments
var notImports = regexp.MustCompile("(?s)```.*?```|~~~.*?~~~|`[^`\n]*`|<!--.*?-->")

// ImportsAgentsMD tells whether a CLAUDE.md imports AGENTS.md
func ImportsAgentsMD(content []byte) bool {
	return importsAgentsMD.Match(notImports.ReplaceAll(content, []byte(" ")))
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

// WriteProjectRules adds rules to dir's AGENTS.md, between the kool
// markers (appended after the user's content), and makes Claude Code read
// them: CLAUDE.md gets a marked section importing AGENTS.md. A file that
// already has a kool section is left as it is, whatever its version: these
// rules come from the binary, which may be older than the ones kool agents
// install downloaded, and updating them is that command's job. CLAUDE.md is
// also left alone when it already imports AGENTS.md, or is a symbolic link
// (often to AGENTS.md itself); AGENTS.md as a link, or any link on the way
// to it, is refused, as in kool agents install. Nothing is written when
// either file has a begin marker without an end marker.
func WriteProjectRules(dir string, rules []byte) (results []FileResult, err error) {
	if !HasMarkers(rules) {
		err = fmt.Errorf("the rules have no %s ... %s markers", beginMarker, endMarker)
		return
	}

	claudePath := filepath.Join(dir, ClaudeRulesFile)
	claudeIsLink := false
	if info, statErr := os.Lstat(claudePath); statErr == nil && info.Mode()&os.ModeSymlink != 0 {
		claudeIsLink = true
	} else if content, readErr := os.ReadFile(claudePath); readErr == nil {
		if _, _, _, open := scanSection(content); open {
			err = fmt.Errorf("%s has a %s marker without %s: fix or remove it", ClaudeRulesFile, beginMarker, endMarker)
			return
		}
	}

	in := &Installer{Root: dir, done: map[string]string{}}

	var fr FileResult
	if fr, err = in.write(dir, ProjectRulesFile, KindRules, func(existing []byte) []byte {
		if HasMarkers(existing) {
			return existing
		}
		return UpsertSection(existing, rules)
	}); err != nil {
		return
	}
	results = append(results, fr)

	if claudeIsLink {
		results = append(results, FileResult{Path: ClaudeRulesFile, Kind: KindRules, Action: ActionSkipped})
		return
	}

	if fr, err = in.write(dir, ClaudeRulesFile, KindRules, func(existing []byte) []byte {
		if HasMarkers(existing) || ImportsAgentsMD(existing) {
			return existing
		}
		return UpsertSection(existing, []byte(claudePointer))
	}); err != nil {
		return
	}
	results = append(results, fr)

	return
}
