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
	// MCP is the Kool MCP server's registration, nil with --no-mcp
	MCP   *MCPResult `json:"mcp,omitempty"`
	Notes []string   `json:"notes,omitempty"`
}

// Installer writes a bundle where the agents read it
type Installer struct {
	// Root is the project root (project install) or the home directory
	// (global install); every path written is under it, or under an
	// agent's relocated config directory (CODEX_HOME, COPILOT_HOME)
	Root   string
	Global bool
	// Getenv reads the variables that relocate an agent's config directory
	Getenv func(string) string
	DryRun bool
	// MCPURL is the Kool MCP server registered for each agent; empty
	// skips the registration
	MCPURL string

	done    map[string]string
	mcpDone map[string]*MCPResult
}

// Install installs the bundle for each target, in order. A file shared by
// two targets (AGENTS.md, .agents/skills) is written once and reported with
// the same action for both.
func (in *Installer) Install(bundle *Bundle, targets []Target) (results []Result, err error) {
	in.done = map[string]string{}
	in.mcpDone = map[string]*MCPResult{}

	for _, t := range targets {
		var result Result
		if result, err = in.installTarget(bundle, t); err != nil {
			return
		}
		if in.MCPURL != "" {
			if result.MCP, err = in.installMCP(t); err != nil {
				return
			}
		}
		results = append(results, result)
	}

	return
}

// resolve returns the directory a target's path is under, and the path
// relative to it
func (in *Installer) resolve(t Target, rel string) (base, relative string) {
	if in.Global {
		return t.GlobalPath(in.Root, rel, in.Getenv)
	}
	return in.Root, rel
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
			base, rel := in.resolve(t, path.Join(skillsDir, name, p))
			if fr, err = in.write(base, rel, KindSkill, func([]byte) []byte { return files[p] }); err != nil {
				return
			}
			result.Files = append(result.Files, fr)
		}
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
	base, rel := in.resolve(t, rulesFile)
	if fr, err = in.write(base, rel, KindRules, render); err != nil {
		return
	}
	result.Files = append(result.Files, fr)

	return
}

// write renders base/rel from its current content and writes it when it
// changed. Nothing is read or written through a symbolic link below base,
// so a link in a checkout can neither leak a file into the rules nor send
// a write outside the chosen directory.
func (in *Installer) write(base, rel, kind string, render func(existing []byte) []byte) (fr FileResult, err error) {
	full := filepath.Join(base, filepath.FromSlash(rel))

	fr = FileResult{Path: in.display(full), Kind: kind}

	if action, ok := in.done[full]; ok {
		fr.Action = action
		return
	}

	if err = checkNoSymlinks(base, rel); err != nil {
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

	if _, _, _, open := scanSection(existing); kind == KindRules && open {
		err = fmt.Errorf("%s has a %s marker without %s: fix or remove it, then run again", fr.Path, beginMarker, endMarker)
		return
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

// checkNoSymlinks fails when the file at base/rel, or any directory between
// base and it, is a symbolic link. base itself may be one (a symlinked home
// or project directory is fine).
func checkNoSymlinks(base, rel string) error {
	current := base
	for _, part := range strings.Split(rel, "/") {
		if part == "" || part == "." {
			continue
		}
		current = filepath.Join(current, part)

		info, err := os.Lstat(current)
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s is a symbolic link: kool does not write through links; remove it or install somewhere else", current)
		}
	}
	return nil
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
// holding the begin marker) and ends (right after the end marker). Only
// marker lines count: a line that starts with the begin marker, and a later
// line that is the end marker, so a marker quoted inside a sentence is
// left alone. open tells whether a begin line has no end line after it.
func findSection(content []byte) (start, end int, ok bool) {
	start, end, ok, _ = scanSection(content)
	return
}

func scanSection(content []byte) (start, end int, ok, open bool) {
	start = -1

	for offset := 0; offset < len(content); {
		lineEnd := bytes.IndexByte(content[offset:], '\n')
		if lineEnd < 0 {
			lineEnd = len(content)
		} else {
			lineEnd += offset
		}

		line := bytes.TrimSpace(content[offset:lineEnd])
		switch {
		case start < 0 && bytes.HasPrefix(line, []byte(beginMarker)):
			start = offset
		case start >= 0 && bytes.Equal(line, []byte(endMarker)):
			end = offset + bytes.Index(content[offset:lineEnd], []byte(endMarker)) + len(endMarker)
			return start, end, true, false
		}

		offset = lineEnd + 1
	}

	if start >= 0 {
		return 0, 0, false, true
	}

	return 0, 0, false, false
}

// CursorRule wraps the rules in a Cursor project rule that is always
// applied, since they are short and every task in the project may need them
func CursorRule(rules []byte) []byte {
	return []byte(fmt.Sprintf("---\ndescription: Kool CLI and Kool Cloud deploy rules, written by kool agents install\nalwaysApply: true\n---\n\n%s\n", bytes.TrimSpace(rules)))
}
