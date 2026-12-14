package agents

import (
	"os"
	"path/filepath"
	"strings"
)

// Found is an agent file or directory that exists in a project
type Found struct {
	Path string `json:"path"`
	// Agent is the ID of the agent it belongs to, empty when shared
	Agent string `json:"agent,omitempty"`
	// LinkTo is where a symbolic link points, relative to the project
	// when it is inside it
	LinkTo string `json:"link_to,omitempty"`
	// Note tells what kool makes of it
	Note string `json:"note,omitempty"`
}

// surveyed are the agent files kool looks for in a project, in the order
// they are reported
var surveyed = []struct {
	rel, agent string
	dir        bool
}{
	{rel: "AGENTS.md"},
	{rel: "AGENTS.override.md", agent: "codex"},
	{rel: "CLAUDE.md", agent: "claude"},
	{rel: ".claude/CLAUDE.md", agent: "claude"},
	{rel: "CLAUDE.local.md", agent: "claude"},
	{rel: ".claude", agent: "claude", dir: true},
	{rel: ".mcp.json", agent: "claude"},
	{rel: ".cursor/rules", agent: "cursor", dir: true},
	{rel: ".cursor/mcp.json", agent: "cursor"},
	{rel: ".cursorrules", agent: "cursor"},
	{rel: ".cursor", agent: "cursor", dir: true},
	{rel: ".codex/config.toml", agent: "codex"},
	{rel: ".codex", agent: "codex", dir: true},
	{rel: ".github/copilot-instructions.md", agent: "copilot"},
	{rel: ".github/instructions", agent: "copilot", dir: true},
	{rel: ".github/skills", agent: "copilot", dir: true},
	{rel: ".github/mcp.json", agent: "copilot"},
	{rel: ".agents", agent: "agents", dir: true},
}

// Survey lists the agent files and directories that exist in a project
// root: what the user already has, which kool reports before (and
// instead of) touching anything. A directory is listed only when none of
// the files under it is.
func Survey(root string) (found []Found) {
	listed := map[string]bool{}

	for _, s := range surveyed {
		full := filepath.Join(root, filepath.FromSlash(s.rel))
		info, err := os.Lstat(full)
		if err != nil {
			continue
		}

		if s.dir {
			covered := false
			for p := range listed {
				covered = covered || strings.HasPrefix(p, s.rel+"/")
			}
			if covered || (!info.IsDir() && info.Mode()&os.ModeSymlink == 0) {
				continue
			}
		}

		f := Found{Path: s.rel, Agent: s.agent}
		if s.dir {
			f.Path += "/"
		}

		if target, isLink := linkTarget(full); isLink {
			f.LinkTo = target
			if rel, relErr := filepath.Rel(root, target); relErr == nil && !strings.HasPrefix(rel, "..") {
				f.LinkTo = filepath.ToSlash(rel)
			}
		}

		f.Note = surveyNote(root, s.rel, full, f.LinkTo)
		found = append(found, f)
		listed[s.rel] = true
	}

	return
}

func surveyNote(root, rel, full, linkTo string) string {
	agentsFull := filepath.Join(root, ProjectRulesFile)

	switch rel {
	case ProjectRulesFile:
		if linkTo != "" {
			return "a symbolic link: kool does not write through it"
		}
		if content, err := os.ReadFile(full); err == nil && HasMarkers(content) {
			return "has a Kool section"
		}
		return "no Kool section yet"
	case "AGENTS.override.md":
		return "Codex reads it instead of AGENTS.md in this directory"
	case ClaudeRulesFile, ".claude/CLAUDE.md":
		if target, isLink := linkTarget(full); isLink {
			if pointsTo(target, agentsFull) {
				return "a link to AGENTS.md: Claude Code reads the Kool rules through it"
			}
			return "a symbolic link: kool does not write through it"
		}
		importPath := "@" + ProjectRulesFile
		if rel != ClaudeRulesFile {
			importPath = "@../" + ProjectRulesFile
		}
		if content, err := os.ReadFile(full); err == nil && importsAgentsMD(content, importPath) {
			return "imports AGENTS.md"
		}
		return "Claude Code reads it instead of AGENTS.md: kool adds an @AGENTS.md import"
	case "CLAUDE.local.md":
		return "makes Claude Code read CLAUDE.md files instead of AGENTS.md"
	}

	return ""
}
