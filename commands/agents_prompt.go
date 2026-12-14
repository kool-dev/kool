package commands

import (
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/agents"
	"os"
	"strings"

	"github.com/spf13/cobra"
)

// KoolAgentsPrompt prints the prompt that has a coding agent merge the Kool
// rules and skills into the project's agent files
type KoolAgentsPrompt struct {
	DefaultKoolService

	Agents []string

	env     environment.EnvStorage
	workDir func() (string, error)
	homeDir func() (string, error)
}

type agentsPromptOutputJSON struct {
	Prompt      string         `json:"prompt"`
	RulesURL    string         `json:"rules_url"`
	SkillsIndex string         `json:"skills_index"`
	Root        string         `json:"root"`
	Found       []agents.Found `json:"found"`
}

// NewKoolAgentsPrompt creates a new handler for kool agents prompt
func NewKoolAgentsPrompt() *KoolAgentsPrompt {
	return &KoolAgentsPrompt{
		*newDefaultKoolService(),
		nil,
		environment.NewEnvStorage(),
		os.Getwd,
		os.UserHomeDir,
	}
}

// NewAgentsPromptCommand initializes the kool agents prompt command
func NewAgentsPromptCommand(prompt *KoolAgentsPrompt) (cmd *cobra.Command) {
	cmd = &cobra.Command{
		Use:   "prompt",
		Short: "Print a prompt for your coding agent to merge the Kool rules and skills into your agent files",
		Long: `Print a ready-to-paste prompt that has your coding agent fetch the Kool rules
(AGENTS.kool.md) and skills (skills.json) and merge them into the project's
existing agent files, without removing anything: the alternative to kool agents
install when you'd rather your agent fit them in. It writes nothing.

The prompt names the agent files the project already has. --agent names the
agents whose skill folders it should use. With --output json the result is
{"prompt", "rules_url", "skills_index", "root", "found"}.`,
		Example: `kool agents prompt
kool agents prompt --agent claude | pbcopy
kool agents prompt --output json`,
		Args: cobra.NoArgs,
		RunE: DefaultCommandRunFunction(prompt),

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().StringSliceVar(&prompt.Agents, "agent", nil, "Agents whose skill folders the prompt names, comma-separated: "+strings.Join(agents.IDs(), ", "))

	return
}

// Execute prints the prompt
func (p *KoolAgentsPrompt) Execute(args []string) (err error) {
	var (
		site    agentsSite
		cwd     string
		home    string
		targets []agents.Target
	)

	if site, err = resolveAgentsSite(p.env, p.Shell()); err != nil {
		return
	}

	for _, id := range p.Agents {
		t, ok := agents.Find(id)
		if !ok {
			return fmt.Errorf("unknown agent %q: pick from %s", id, strings.Join(agents.IDs(), ", "))
		}
		targets = append(targets, t)
	}

	if cwd, err = p.workDir(); err != nil {
		return
	}
	home, _ = p.homeDir()

	root, _ := findProjectRoot(cwd, home)
	found := agents.Survey(root)
	prompt := mergePrompt(site.BaseURL, found, targets)

	if p.Shell().IsJSONOutput() {
		if found == nil {
			found = []agents.Found{}
		}
		return printJSONResult(p.Shell(), agentsPromptOutputJSON{
			Prompt:      prompt,
			RulesURL:    rulesURL(site.BaseURL),
			SkillsIndex: skillsIndexURL(site.BaseURL),
			Root:        root,
			Found:       found,
		})
	}

	p.Shell().Println(prompt)
	return
}

func rulesURL(base string) string {
	return strings.TrimRight(base, "/") + "/agents/AGENTS.kool.md"
}

func skillsIndexURL(base string) string {
	return strings.TrimRight(base, "/") + "/skills.json"
}

// skillDirs names where the skills go, for the chosen agents, or for every
// agent when none was chosen
func skillDirs(targets []agents.Target) string {
	if len(targets) == 0 {
		targets = agents.Targets
	}

	var dirs []string
	seen := map[string]bool{}
	for _, t := range targets {
		if seen[t.SkillsDir] {
			continue
		}
		seen[t.SkillsDir] = true

		var names []string
		for _, other := range targets {
			if other.SkillsDir == t.SkillsDir {
				names = append(names, other.Name)
			}
		}
		dirs = append(dirs, fmt.Sprintf("%s/ (%s)", t.SkillsDir, strings.Join(names, ", ")))
	}

	if len(targets) == len(agents.Targets) {
		return "the skills folder your agent reads: " + strings.Join(dirs, ", ")
	}
	return strings.Join(dirs, " and ")
}

// mergePrompt is what a coding agent needs to merge the Kool rules and
// skills into a project without losing anything
func mergePrompt(base string, found []agents.Found, targets []agents.Target) string {
	existing := "none yet"
	if len(found) > 0 {
		var paths []string
		for _, f := range found {
			paths = append(paths, describeFound(f))
		}
		existing = strings.Join(paths, "; ")
	}

	return strings.Join([]string{
		"Set up this project for Kool (https://kool.dev): merge the Kool rules and skills into its agent files without losing anything already there.",
		"",
		fmt.Sprintf("1. Fetch the Kool rules: %s. They are one section between a `<!-- kool:begin ... -->` line and a `<!-- kool:end -->` line.", rulesURL(base)),
		fmt.Sprintf("2. Read the agent instruction files the project has (kool found: %s).", existing),
		"3. Put the Kool section, markers included, at the end of AGENTS.md at the project root (create AGENTS.md if it is missing): Claude Code, Codex, Cursor and GitHub Copilot all read it, and the markers let `kool agents install` update the section later. If AGENTS.md already has a Kool section, replace only what is between its markers. Never remove, reorder or reword anything outside the markers. Where a Kool rule contradicts an instruction already there, keep the existing one and tell me.",
		"4. Claude Code reads AGENTS.md only when there is no CLAUDE.md. If the project has a CLAUDE.md that does not import AGENTS.md, add a line `@AGENTS.md` to it (in .claude/CLAUDE.md, `@../AGENTS.md`). Leave a CLAUDE.md that is a link to AGENTS.md as it is. Don't create CLAUDE.md, Cursor rules, .github/copilot-instructions.md or other agent-specific files.",
		fmt.Sprintf("5. Fetch the skills index %s. For each skill, download every file it lists, check its sha256, and save it under %s, as <skill name>/<path> (for example kool-cloud-deploy/SKILL.md). Don't change skills you already have under other names.", skillsIndexURL(base), skillDirs(targets)),
		"6. Change nothing else. When you are done, show me the diff of every file you changed.",
	}, "\n")
}
