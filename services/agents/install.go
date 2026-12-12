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
	// ActionSkipped reports a file kool left alone on purpose: Detail says why
	ActionSkipped = "skipped"
	// ActionRemove reports a skill file an earlier install wrote that the
	// new skills no longer have
	ActionRemove = "remove"
)

// Kinds of file written
const (
	KindSkill    = "skill"
	KindRules    = "rules"
	KindManifest = "manifest"
)

// FileResult is what happened, or would happen, to one file
type FileResult struct {
	Path   string `json:"path"`
	Kind   string `json:"kind"`
	Action string `json:"action"`
	// Detail says what was done (a section appended, an import added), or
	// why the file was left alone
	Detail string `json:"detail,omitempty"`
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

// RulesMode tells what happens to an AGENTS.md that already has a Kool
// section
type RulesMode int

const (
	// UpdateSection replaces the Kool section with the rules given
	// (kool agents install, whose rules come from kool.dev)
	UpdateSection RulesMode = iota
	// KeepSection leaves an existing Kool section as it is (kool create and
	// kool cloud setup: the binary's rules may be older than the ones kool
	// agents install downloaded)
	KeepSection
)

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

	done       map[string]FileResult
	skillsDone map[string][]FileResult
	pointer    *claudePointerResult
	// mcpPlanned holds the MCP config files the chosen agents write, so an
	// agent sharing one (Copilot and the project's .mcp.json) picks the
	// same file in a dry run as in the real run
	mcpPlanned map[string]bool
	// mcpPlannedContent is each MCP config as this install leaves it
	mcpPlannedContent map[string][]byte
}

type claudePointerResult struct {
	files []FileResult
	notes []string
}

func (in *Installer) init() {
	if in.done == nil {
		in.done = map[string]FileResult{}
		in.mcpPlannedContent = map[string][]byte{}
		in.skillsDone = map[string][]FileResult{}
		in.mcpPlanned = map[string]bool{}
	}
}

// Install installs the bundle for each target, in order. A file shared by
// two targets (AGENTS.md, .agents/skills) is written once and reported with
// the same action for both. A file kool must not change is skipped with the
// reason; on an I/O error, the results so far are returned with it, so the
// caller can still report what was done.
func (in *Installer) Install(bundle *Bundle, targets []Target) (results []Result, err error) {
	in.init()

	if !in.Global {
		for _, t := range targets {
			if t.MCP.File != "" {
				in.mcpPlanned[t.MCP.File] = true
			}
		}
	}

	for _, t := range targets {
		result, targetErr := in.installTarget(bundle, t)
		if targetErr == nil && in.MCPURL != "" {
			result.MCP, targetErr = in.installMCP(t)
		}
		results = append(results, result)
		if targetErr != nil {
			return results, targetErr
		}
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

	skillsDir := t.SkillsDir
	if in.Global {
		skillsDir = t.GlobalSkillsDir
	}

	var files []FileResult
	files, err = in.installSkills(bundle, t, skillsDir)
	result.Files = append(result.Files, files...)
	if err != nil {
		return
	}

	if !in.Global {
		var notes []string
		files, notes, err = in.projectRules(bundle.Rules, UpdateSection, t.ID == ClaudeID)
		result.Files = append(result.Files, files...)
		result.Notes = append(result.Notes, notes...)
		return
	}

	if t.GlobalRulesFile == "" {
		if t.GlobalRulesNote != "" {
			result.Notes = append(result.Notes, t.GlobalRulesNote)
		}
		return
	}

	var fr FileResult
	base, rel := in.resolve(t, t.GlobalRulesFile)
	fr, err = in.write(base, rel, KindRules, func(existing []byte, _ bool) ([]byte, string) {
		return UpsertSection(existing, bundle.Rules), sectionDetail(existing)
	})
	result.Files = append(result.Files, fr)

	return
}

// sectionDetail says what UpsertSection does to existing
func sectionDetail(existing []byte) string {
	if HasMarkers(existing) {
		return "Kool section updated in place"
	}
	if len(bytes.TrimSpace(existing)) > 0 {
		return "Kool section appended; the rest of the file is kept"
	}
	return ""
}

// installSkills writes every skill's files under skillsDir, and removes the
// files an earlier install wrote there that the bundle no longer has (as
// listed in the skills manifest, when they are still as kool wrote them)
func (in *Installer) installSkills(bundle *Bundle, t Target, skillsDir string) (files []FileResult, err error) {
	base, relDir := in.resolve(t, skillsDir)
	dirFull := filepath.Join(base, filepath.FromSlash(relDir))

	if cached, ok := in.skillsDone[dirFull]; ok {
		return cached, nil
	}
	defer func() {
		if err == nil {
			in.skillsDone[dirFull] = files
		}
	}()

	names := make([]string, 0, len(bundle.SkillFiles))
	for name := range bundle.SkillFiles {
		names = append(names, name)
	}
	sort.Strings(names)

	installed := map[string]string{}
	listed := map[string]bool{}
	for _, name := range names {
		skill := bundle.SkillFiles[name]
		paths := make([]string, 0, len(skill))
		for p := range skill {
			paths = append(paths, p)
		}
		sort.Strings(paths)

		for _, p := range paths {
			content := skill[p]
			rel := path.Join(name, p)
			listed[rel] = true

			var fr FileResult
			fr, err = in.write(base, path.Join(relDir, rel), KindSkill, func([]byte, bool) ([]byte, string) { return content, "" })
			files = append(files, fr)
			if err != nil {
				return
			}
			if fr.Action != ActionSkipped {
				installed[rel] = sha256Hex(content)
			}
		}
	}

	var removed []FileResult
	removed, err = in.removeStaleSkills(base, relDir, listed)
	files = append(files, removed...)
	if err != nil {
		return
	}

	var fr FileResult
	fr, err = in.writeSkillsManifest(base, relDir, bundle.Index.Version, installed)
	if fr.Path != "" {
		files = append(files, fr)
	}

	return
}

// projectRules writes the rules into the project's AGENTS.md, the one file
// every agent reads, between the Kool markers: appended after the user's
// content, or updated in place (mode). For Claude Code (claude), a
// CLAUDE.md that exists gets an @AGENTS.md import in a marked section,
// since Claude Code reads AGENTS.md only when the project has no CLAUDE.md.
// No other file is ever touched, and no CLAUDE.md is created.
func (in *Installer) projectRules(rules []byte, mode RulesMode, claude bool) (files []FileResult, notes []string, err error) {
	in.init()

	var fr FileResult
	fr, err = in.write(in.Root, ProjectRulesFile, KindRules, func(existing []byte, _ bool) ([]byte, string) {
		if mode == KeepSection && HasMarkers(existing) {
			return nil, "already has a Kool section, kept as it is (kool agents install updates it)"
		}
		return UpsertSection(existing, rules), sectionDetail(existing)
	})
	files = append(files, fr)
	if err != nil || !claude {
		return
	}

	if in.pointer == nil {
		in.pointer = &claudePointerResult{}
		in.pointer.files, in.pointer.notes, err = in.claudePointer(fr)
	}
	files = append(files, in.pointer.files...)
	notes = append(notes, in.pointer.notes...)

	return
}

// claudeFiles are the project files that make Claude Code read CLAUDE.md
// instead of AGENTS.md, with the import that reaches AGENTS.md from each
var claudeFiles = []struct{ rel, importPath string }{
	{ClaudeRulesFile, "@" + ProjectRulesFile},
	{".claude/CLAUDE.md", "@../" + ProjectRulesFile},
}

// claudePointer makes Claude Code read AGENTS.md: the first CLAUDE.md that
// exists gets a marked section with the import, unless it already imports
// AGENTS.md or is a link to it. A CLAUDE.md that is a link elsewhere is
// left alone, and none is created: Claude Code reads AGENTS.md itself when
// the project has none.
func (in *Installer) claudePointer(agentsResult FileResult) (files []FileResult, notes []string, err error) {
	agentsFull := filepath.Join(in.Root, ProjectRulesFile)

	if target, isLink := linkTarget(agentsFull); isLink && pointsTo(target, filepath.Join(in.Root, ClaudeRulesFile)) {
		files = append(files, FileResult{Path: ClaudeRulesFile, Kind: KindRules, Action: ActionSkipped,
			Detail: "AGENTS.md is a link to it: add the Kool section to CLAUDE.md yourself, or run kool agents prompt for your agent to do it"})
		return
	}

	for _, cf := range claudeFiles {
		full := filepath.Join(in.Root, filepath.FromSlash(cf.rel))
		if _, statErr := os.Lstat(full); statErr != nil {
			continue
		}

		if target, isLink := linkTarget(full); isLink {
			if pointsTo(target, agentsFull) {
				files = append(files, FileResult{Path: cf.rel, Kind: KindRules, Action: ActionUnchanged,
					Detail: "a link to AGENTS.md: Claude Code reads the Kool rules through it"})
			} else {
				files = append(files, FileResult{Path: cf.rel, Kind: KindRules, Action: ActionSkipped,
					Detail: fmt.Sprintf("a symbolic link to %s; kool does not write through links: add a line %s to it yourself", target, cf.importPath)})
			}
			return
		}

		if agentsResult.Action == ActionSkipped {
			files = append(files, FileResult{Path: cf.rel, Kind: KindRules, Action: ActionSkipped,
				Detail: "AGENTS.md was left alone, so no import of it was added"})
			return
		}

		pointer := []byte(beginMarker + " (written by kool: Claude Code reads AGENTS.md through this import) -->\n" + cf.importPath + "\n" + endMarker + "\n")

		var fr FileResult
		fr, err = in.write(in.Root, cf.rel, KindRules, func(existing []byte, _ bool) ([]byte, string) {
			if importsAgentsMD(existing, cf.importPath) {
				return nil, "already imports AGENTS.md"
			}
			if HasMarkers(existing) {
				return UpsertSection(existing, pointer), "Kool section is now an import of AGENTS.md"
			}
			return UpsertSection(existing, pointer), cf.importPath + " import appended, so Claude Code reads AGENTS.md; the rest of the file is kept"
		})
		files = append(files, fr)
		return
	}

	if _, statErr := os.Lstat(filepath.Join(in.Root, "CLAUDE.local.md")); statErr == nil {
		notes = append(notes, "CLAUDE.local.md makes Claude Code read CLAUDE.md files instead of AGENTS.md: add a line @AGENTS.md to it (kool leaves personal files alone)")
		return
	}

	notes = append(notes, "no CLAUDE.md here: Claude Code 2.1.277 and later reads AGENTS.md directly (older versions need a CLAUDE.md holding @AGENTS.md)")
	return
}

// linkTarget tells whether name is a symbolic link, and where it points
// (absolute)
func linkTarget(name string) (target string, isLink bool) {
	info, err := os.Lstat(name)
	if err != nil || info.Mode()&os.ModeSymlink == 0 {
		return "", false
	}

	if target, err = os.Readlink(name); err != nil {
		return "", true
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(filepath.Dir(name), target)
	}
	return filepath.Clean(target), true
}

// pointsTo tells whether a link target is the file name, directly or after
// resolving every link on the way
func pointsTo(target, name string) bool {
	if filepath.Clean(target) == filepath.Clean(name) {
		return true
	}

	resolvedTarget, err1 := filepath.EvalSymlinks(target)
	resolvedName, err2 := filepath.EvalSymlinks(name)
	return err1 == nil && err2 == nil && resolvedTarget == resolvedName
}

// write renders base/rel from its current content and writes it when it
// changed. render returns nil to leave the file as it is, with the reason.
// A file kool must not change is skipped with the reason, never an error:
// a symbolic link below base (so a link in a checkout can neither leak a
// file into the rules nor send a write outside the chosen directory), a
// read-only file, or a broken Kool section. err is an I/O failure.
func (in *Installer) write(base, rel, kind string, render func(existing []byte, exists bool) ([]byte, string)) (fr FileResult, err error) {
	in.init()
	full := filepath.Join(base, filepath.FromSlash(rel))

	fr = FileResult{Path: in.display(full), Kind: kind}

	if done, ok := in.done[full]; ok {
		return done, nil
	}
	defer func() {
		if err == nil {
			in.done[full] = fr
		}
	}()

	skip := func(reason string) (FileResult, error) {
		fr.Action, fr.Detail = ActionSkipped, reason
		return fr, nil
	}

	if linkErr := checkNoSymlinks(base, rel); linkErr != nil {
		return skip(linkErr.Error())
	}

	info, statErr := os.Stat(full)
	if statErr == nil && !info.Mode().IsRegular() {
		return skip("not a regular file; kool left it alone")
	}

	existing, readErr := os.ReadFile(full)
	exists := true
	switch {
	case os.IsNotExist(readErr):
		fr.Action = ActionCreate
		existing, exists = nil, false
	case readErr != nil:
		err = readErr
		return
	default:
		fr.Action = ActionUpdate
	}

	if _, _, _, open := scanSection(existing); kind == KindRules && open {
		return skip(fmt.Sprintf("has a %s marker without %s: fix or remove it, then run again", beginMarker, endMarker))
	}

	content, detail := render(existing, exists)
	fr.Detail = detail
	switch {
	case content == nil && exists:
		fr.Action = ActionUnchanged
		return
	case content == nil:
		return skip(detail)
	case exists && bytes.Equal(existing, content):
		fr.Action, fr.Detail = ActionUnchanged, ""
		return
	}

	if exists && info != nil && info.Mode().Perm()&0o200 == 0 {
		return skip("read-only: kool does not change read-only files; make it writable and run again")
	}

	if in.DryRun {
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
		// a Windows junction (or another reparse point) reads as irregular:
		// a link as well
		if info.Mode()&(os.ModeSymlink|os.ModeIrregular) != 0 {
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
// failed write never leaves a half-written file behind. A file with other
// hard links is written in place instead, so every link keeps seeing it
// (a rename would leave the other links on the old content).
func writeFile(name string, content []byte) (err error) {
	mode := os.FileMode(0o644)
	if info, statErr := os.Stat(name); statErr == nil {
		mode = info.Mode().Perm()
		if hardLinks(info) > 1 {
			return writeInPlace(name, content)
		}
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

func writeInPlace(name string, content []byte) (err error) {
	f, err := os.OpenFile(name, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return
	}
	if _, err = f.Write(content); err != nil {
		_ = f.Close()
		return
	}
	return f.Close()
}

// HasMarkers tells whether content holds a kool:begin ... kool:end section
func HasMarkers(content []byte) bool {
	_, _, ok := findSection(content)
	return ok
}

// UpsertSection replaces the kool:begin ... kool:end section of existing
// with the one in section, or appends it when existing has none. Nothing
// outside the section changes, and the section takes the file's line
// endings (CRLF in a CRLF file).
func UpsertSection(existing, section []byte) []byte {
	block := bytes.TrimSpace(section)
	if start, end, ok := findSection(section); ok {
		block = section[start:end]
	}
	block = bytes.ReplaceAll(block, []byte("\r\n"), []byte("\n"))

	newline := []byte("\n")
	if usesCRLF(existing) {
		newline = []byte("\r\n")
		block = bytes.ReplaceAll(block, []byte("\n"), newline)
	}

	if start, end, ok := findSection(existing); ok {
		out := make([]byte, 0, len(existing)-(end-start)+len(block))
		out = append(out, existing[:start]...)
		out = append(out, block...)
		return append(out, existing[end:]...)
	}

	trimmed := bytes.TrimRight(existing, "\r\n\t ")
	if len(trimmed) == 0 {
		return append(append([]byte{}, block...), newline...)
	}

	out := append(append([]byte{}, trimmed...), newline...)
	out = append(out, newline...)
	out = append(out, block...)
	return append(out, newline...)
}

// usesCRLF tells whether a file's lines end with CRLF: most of them do
func usesCRLF(content []byte) bool {
	lf := bytes.Count(content, []byte("\n"))
	crlf := bytes.Count(content, []byte("\r\n"))
	return crlf > 0 && crlf*2 >= lf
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
