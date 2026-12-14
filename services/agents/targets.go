package agents

import (
	"os"
	"path/filepath"
	"strings"
)

// Target is a coding agent and where it reads skills and rules.
// Paths are slash-separated; project paths are relative to the project
// root and global paths relative to the user's home directory. In a
// project, the rules of every agent go into AGENTS.md (ProjectRulesFile),
// which they all read; Claude Code also gets an import of it in an
// existing CLAUDE.md.
type Target struct {
	ID   string
	Name string

	SkillsDir string

	GlobalSkillsDir string
	// GlobalRulesFile is empty when the agent keeps user-level rules
	// outside the file system (in its settings)
	GlobalRulesFile string
	GlobalRulesNote string

	// Detect lists files or directories that show the agent is used in
	// the project; GlobalDetect the same under the home directory
	Detect       []string
	GlobalDetect []string

	// ConfigDir is the agent's own directory under the home directory, and
	// ConfigEnv the variable that relocates it (CODEX_HOME, COPILOT_HOME):
	// when set, global paths and markers under ConfigDir move with it
	ConfigDir string
	ConfigEnv string

	// MCP is how the agent registers the Kool MCP server
	MCP MCPConfig
}

// GlobalPath resolves a global path of the target to the directory it is
// under and its path relative to it: the home directory, or the agent's
// relocated config directory
func (t Target) GlobalPath(home, rel string, getenv func(string) string) (base, relative string) {
	if t.ConfigEnv != "" && getenv != nil {
		if dir := getenv(t.ConfigEnv); dir != "" {
			if rel == t.ConfigDir {
				return dir, "."
			}
			if strings.HasPrefix(rel, t.ConfigDir+"/") {
				return dir, strings.TrimPrefix(rel, t.ConfigDir+"/")
			}
		}
	}

	return home, rel
}

// Targets lists the agents kool can install for, in the order shown to
// the user. Locations follow each agent's documentation:
//   - Claude Code: https://code.claude.com/docs/en/skills and
//     https://code.claude.com/docs/en/memory (skills are also /slash
//     commands, so no separate command file is needed). Since 2.1.277 it
//     reads AGENTS.md when the project has no CLAUDE.md, .claude/CLAUDE.md
//     or CLAUDE.local.md; with one, only the CLAUDE.md files, so an
//     existing CLAUDE.md gets an @AGENTS.md import.
//   - Cursor: https://cursor.com/docs/skills and https://cursor.com/docs/rules
//     (AGENTS.md in the project root and subdirectories; user rules live in
//     Cursor's settings, not in a file)
//   - Codex: https://developers.openai.com/codex/skills and
//     https://developers.openai.com/codex/guides/agents-md (AGENTS.md from
//     the git root down, AGENTS.override.md first; $CODEX_HOME)
//   - GitHub Copilot: https://docs.github.com/en/copilot (the CLI combines
//     AGENTS.md, CLAUDE.md and .github/copilot-instructions.md; agent
//     skills; the CLI's ~/.copilot directory, relocated by $COPILOT_HOME)
//   - Any agent that reads AGENTS.md and .agents/skills: https://agents.md
//
// The Kool MCP server is registered by URL only: each agent signs in with
// OAuth itself, so no token is ever written. MCP config locations:
//   - Claude Code: https://code.claude.com/docs/en/mcp (project .mcp.json,
//     "type": "http" required; user scope lives in ~/.claude.json, which
//     kool never edits: it prints the claude mcp add command)
//   - Cursor: https://cursor.com/docs/context/mcp (.cursor/mcp.json and
//     ~/.cursor/mcp.json, a remote server is a url without a type)
//   - Codex: https://developers.openai.com/codex/mcp (TOML, project config
//     only in trusted projects: kool prints codex mcp add)
//   - GitHub Copilot CLI: https://docs.github.com/en/copilot/how-tos/copilot-cli/customize-copilot/add-mcp-servers
//     (project .mcp.json, read first, or .github/mcp.json; "type": "http",
//     tools default to all; the user config is written by copilot mcp add)
var Targets = []Target{
	{
		ID:              "claude",
		Name:            "Claude Code",
		SkillsDir:       ".claude/skills",
		GlobalSkillsDir: ".claude/skills",
		GlobalRulesFile: ".claude/CLAUDE.md",
		Detect:          []string{".claude", "CLAUDE.md", "CLAUDE.local.md", ".mcp.json"},
		GlobalDetect:    []string{".claude"},
		MCP: MCPConfig{
			File:          ".mcp.json",
			ServersKey:    "mcpServers",
			Type:          "http",
			Command:       "claude mcp add --transport http kool %s",
			GlobalCommand: "claude mcp add --transport http --scope user kool %s",
			SignIn:        "run /mcp in Claude Code (approve the project's kool server if it asks), choose Authenticate for kool and sign in to {site}",
		},
	},
	{
		ID:              "cursor",
		Name:            "Cursor",
		SkillsDir:       ".cursor/skills",
		GlobalSkillsDir: ".cursor/skills",
		GlobalRulesNote: "Cursor keeps user rules in its settings, not in a file: only the skills were installed",
		Detect:          []string{".cursor", ".cursorrules"},
		GlobalDetect:    []string{".cursor"},
		MCP: MCPConfig{
			File:       ".cursor/mcp.json",
			GlobalFile: ".cursor/mcp.json",
			ServersKey: "mcpServers",
			SignIn:     "sign in to kool ({site}) from Cursor's MCP settings",
		},
	},
	{
		ID:              "codex",
		Name:            "OpenAI Codex",
		SkillsDir:       ".agents/skills",
		GlobalSkillsDir: ".agents/skills",
		GlobalRulesFile: ".codex/AGENTS.md",
		Detect:          []string{".codex", "AGENTS.override.md"},
		GlobalDetect:    []string{".codex"},
		ConfigDir:       ".codex",
		ConfigEnv:       "CODEX_HOME",
		MCP: MCPConfig{
			Command:       "codex mcp add kool --url %s",
			GlobalCommand: "codex mcp add kool --url %s",
			SignIn:        "the command adds it to your user config; then run 'codex mcp login kool' and sign in to {site}",
		},
	},
	{
		ID:              "copilot",
		Name:            "GitHub Copilot",
		SkillsDir:       ".github/skills",
		GlobalSkillsDir: ".copilot/skills",
		GlobalRulesFile: ".copilot/copilot-instructions.md",
		Detect:          []string{".github/copilot-instructions.md", ".github/instructions", ".github/skills", ".github/mcp.json"},
		GlobalDetect:    []string{".copilot"},
		ConfigDir:       ".copilot",
		ConfigEnv:       "COPILOT_HOME",
		MCP: MCPConfig{
			File:          ".github/mcp.json",
			SharedFile:    ".mcp.json",
			ServersKey:    "mcpServers",
			AllowBare:     true,
			Type:          "http",
			Command:       "copilot mcp add --transport http kool %s",
			GlobalCommand: "copilot mcp add --transport http kool %s",
			SignIn:        "sign in to {site} if the Copilot CLI asks; https://kool.dev/docs/mcp has the API token option for agents that can't",
		},
	},
	{
		ID:              "agents",
		Name:            "Other agents (AGENTS.md)",
		SkillsDir:       ".agents/skills",
		GlobalSkillsDir: ".agents/skills",
		GlobalRulesNote: "there is no shared user-level AGENTS.md: only the skills were installed",
		Detect:          []string{"AGENTS.md", ".agents"},
		GlobalDetect:    []string{".agents"},
	},
}

// IDs lists every target ID, in order
func IDs() (ids []string) {
	for _, t := range Targets {
		ids = append(ids, t.ID)
	}
	return
}

// Find returns the target with the given ID
func Find(id string) (Target, bool) {
	id = strings.ToLower(strings.TrimSpace(id))
	for _, t := range Targets {
		if t.ID == id {
			return t, true
		}
	}
	return Target{}, false
}

// Detect lists the targets whose markers exist under dir: the project root,
// or the home directory for a global install, where getenv resolves a
// relocated config directory (CODEX_HOME, COPILOT_HOME)
func Detect(dir string, global bool, getenv func(string) string) (found []Target) {
	for _, t := range Targets {
		markers := t.Detect
		if global {
			markers = t.GlobalDetect
		}

		for _, marker := range markers {
			base := dir
			if global {
				base, marker = t.GlobalPath(dir, marker, getenv)
			}
			if _, err := os.Lstat(filepath.Join(base, filepath.FromSlash(marker))); err == nil {
				found = append(found, t)
				break
			}
		}
	}
	return
}
