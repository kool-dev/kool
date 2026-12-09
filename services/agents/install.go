package agents

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
)

const (
	beginMarker = "<!-- kool:begin"
	endMarker   = "<!-- kool:end -->"
)

// Actions reported for each file
const (
	ActionCreate    = "create"
	ActionUpdate    = "update"
	ActionUnchanged = "unchanged"
)

// Kinds of file written
const (
	KindSkill = "skill"
	KindRules = "rules"
)

// FileResult is what happened, or would happen, to one file
type FileResult struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Action string `json:"action"`
}

// Result is what an install did for one agent
type Result struct {
	Agent string       `json:"agent"`
	Name  string       `json:"name"`
	Files []FileResult `json:"files"`
	Notes []string     `json:"notes,omitempty"`
}

// Installer writes a bundle where the agents read it
type Installer struct {
	// Root is the project root (project install) or the home directory
	// (global install); every path written is under it, except a global
	// Codex AGENTS.md when CodexHome is set
	Root      string
	Global    bool
	CodexHome string
	DryRun    bool

	done map[string]string
}

// Install installs the bundle for each target, in order. A file shared by
// two targets (AGENTS.md, .agents/skills) is written once and reported with
// the same action for both.
func (in *Installer) Install(bundle *Bundle, targets []Target) (results []Result, err error) {
	in.done = map[string]string{}

	for _, t := range targets {
		var result Result
		if result, err = in.installTarget(bundle, t); err != nil {
			return
		}
		results = append(results, result)
	}

	return
}

func (in *Installer) installTarget(bundle *Bundle, t Target) (result Result, err error) {
	result = Result{Agent: t.ID, Name: t.Name, Files: []FileResult{}}

	skillsDir, rulesFile, note := t.SkillsDir, t.RulesFile, ""
	if in.Global {
		skillsDir, rulesFile, note = t.GlobalSkillsDir, t.GlobalRulesFile, t.GlobalRulesNote
	}

	names := make([]string, 0, len(bundle.SkillFiles))
	for name := range bundle.SkillFiles {
		names = append(names, name)
	}
	sort.Strings(names)

	for _, name := range names {
		files := bundle.SkillFiles[name]
		paths := make([]string, 0, len(files))
		for p := range files {
			paths = append(paths, p)
		}
		sort.Strings(paths)

		for _, p := range paths {
			var fr FileResult
			if fr, err = in.write(path.Join(skillsDir, name, p), KindSkill, func([]byte) []byte { return files[p] }); err != nil {
				return
			}
			result.Files = append(result.Files, fr)
		}
	}

	if in.Global && t.ID == "codex" && in.CodexHome != "" {
		rulesFile = filepath.ToSlash(filepath.Join(in.CodexHome, "AGENTS.md"))
	}

	if rulesFile == "" {
		if note != "" {
			result.Notes = append(result.Notes, note)
		}
		return
	}

	render := func(existing []byte) []byte { return UpsertSection(existing, bundle.Rules) }
	if t.RulesFormat == RulesCursorMDC {
		render = func([]byte) []byte { return CursorRule(bundle.Rules) }
	}

	var fr FileResult
	if fr, err = in.write(rulesFile, KindRules, render); err != nil {
		return
	}
	result.Files = append(result.Files, fr)

	return
}

// write renders a file from its current content and writes it when it
// changed. rel is relative to Root unless it is absolute.
func (in *Installer) write(rel, kind string, render func(existing []byte) []byte) (fr FileResult, err error) {
	full := filepath.FromSlash(rel)
	if !filepath.IsAbs(full) {
		full = filepath.Join(in.Root, full)
	}

	fr = FileResult{Path: in.display(full), Kind: kind}

	if action, ok := in.done[full]; ok {
		fr.Action = action
		return
	}

	existing, readErr := os.ReadFile(full)
	switch {
	case os.IsNotExist(readErr):
		fr.Action = ActionCreate
		existing = nil
	case readErr != nil:
		err = readErr
		return
	default:
		fr.Action = ActionUpdate
	}

	content := render(existing)
	if fr.Action == ActionUpdate && bytes.Equal(existing, content) {
		fr.Action = ActionUnchanged
	}

	in.done[full] = fr.Action

	if in.DryRun || fr.Action == ActionUnchanged {
		return
	}

	if err = os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		return
	}

	err = writeFile(full, content)
	return
}

// display shows project paths relative to the project root, and global
// ones as absolute paths
func (in *Installer) display(full string) string {
	if !in.Global {
		if rel, err := filepath.Rel(in.Root, full); err == nil && !strings.HasPrefix(rel, "..") {
			return filepath.ToSlash(rel)
		}
	}
	return full
}

// writeFile writes through a temporary file in the same directory, so a
// failed write never leaves a half-written file behind
func writeFile(name string, content []byte) (err error) {
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(name); statErr == nil {
		mode = info.Mode().Perm()
	}

	tmp, err := os.CreateTemp(filepath.Dir(name), "."+filepath.Base(name)+".kool-*")
	if err != nil {
		return
	}
	defer func() {
		if err != nil {
			_ = os.Remove(tmp.Name())
		}
	}()

	if _, err = tmp.Write(content); err != nil {
		_ = tmp.Close()
		return
	}
	if err = tmp.Close(); err != nil {
		return
	}
	if err = os.Chmod(tmp.Name(), mode); err != nil {
		return
	}

	return os.Rename(tmp.Name(), name)
}

// HasMarkers tells whether content holds a kool:begin ... kool:end section
func HasMarkers(content []byte) bool {
	_, _, ok := findSection(content)
	return ok
}

// UpsertSection replaces the kool:begin ... kool:end section of existing
// with the one in section, or appends it when existing has none
func UpsertSection(existing, section []byte) []byte {
	block := bytes.TrimSpace(section)
	if start, end, ok := findSection(section); ok {
		block = section[start:end]
	}

	if start, end, ok := findSection(existing); ok {
		out := make([]byte, 0, len(existing)-(end-start)+len(block))
		out = append(out, existing[:start]...)
		out = append(out, block...)
		return append(out, existing[end:]...)
	}

	trimmed := bytes.TrimRight(existing, "\r\n\t ")
	if len(trimmed) == 0 {
		return append(append([]byte{}, block...), '\n')
	}

	out := append(append([]byte{}, trimmed...), '\n', '\n')
	out = append(out, block...)
	return append(out, '\n')
}

// findSection returns where the section starts (the beginning of the line
// holding the begin marker) and ends (right after the end marker)
func findSection(content []byte) (start, end int, ok bool) {
	begin := bytes.Index(content, []byte(beginMarker))
	if begin < 0 {
		return
	}

	rel := bytes.Index(content[begin:], []byte(endMarker))
	if rel < 0 {
		return
	}

	start = bytes.LastIndexByte(content[:begin], '\n') + 1
	end = begin + rel + len(endMarker)
	ok = true
	return
}

// CursorRule wraps the rules in a Cursor project rule that is always
// applied, since they are short and every task in the project may need them
func CursorRule(rules []byte) []byte {
	return []byte(fmt.Sprintf("---\ndescription: Kool CLI and Kool Cloud deploy rules, written by kool agents install\nalwaysApply: true\n---\n\n%s\n", bytes.TrimSpace(rules)))
}
