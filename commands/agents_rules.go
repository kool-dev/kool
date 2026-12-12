package commands

import (
	"fmt"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/agents"
	"strings"

	"github.com/spf13/cobra"
)

// noAgentsMDFlag opts out of writing the Kool rules for coding agents
const noAgentsMDFlag = "no-agents-md"

// rulesReaders says which agents read the project's AGENTS.md
const rulesReaders = "Claude Code, Codex, Cursor and GitHub Copilot read AGENTS.md"

// agentRulesWriter writes the Kool rules for coding agents into a project
type agentRulesWriter func(dir string) ([]agents.FileResult, []string, error)

// writeEmbeddedAgentRules writes the rules embedded in this kool binary
func writeEmbeddedAgentRules(dir string) (results []agents.FileResult, notes []string, err error) {
	var rules []byte
	if rules, err = agents.EmbeddedRules(); err != nil {
		return
	}

	return agents.WriteProjectRules(dir, rules)
}

// addNoAgentsMDFlag adds the flag that skips writing the rules
func addNoAgentsMDFlag(cmd *cobra.Command, skip *bool) {
	cmd.Flags().BoolVar(skip, noAgentsMDFlag, false, "Don't write the Kool rules for coding agents (a section in AGENTS.md, and an @AGENTS.md import in an existing CLAUDE.md)")
}

// describeFile says in a few words what happened to one rules file
func describeFile(fr agents.FileResult, dryRun bool) string {
	verb := map[string]string{
		agents.ActionCreate:    "created",
		agents.ActionUpdate:    "updated",
		agents.ActionUnchanged: "unchanged",
		agents.ActionSkipped:   "left alone",
		agents.ActionRemove:    "removed",
	}[fr.Action]
	if dryRun {
		switch fr.Action {
		case agents.ActionCreate:
			verb = "would be created"
		case agents.ActionUpdate:
			verb = "would be updated"
		case agents.ActionRemove:
			verb = "would be removed"
		}
	}

	if fr.Detail == "" {
		return fr.Path + " " + verb
	}
	if fr.Action == agents.ActionSkipped {
		return fmt.Sprintf("%s %s (%s)", fr.Path, verb, fr.Detail)
	}
	return fmt.Sprintf("%s %s: %s", fr.Path, verb, fr.Detail)
}

// writeProjectAgentRules writes the Kool rules into dir and says what it
// did, file by file. Nothing it does fails the command: the command's own
// work is done, and a file kool left alone comes with the reason and the
// way to let the user's agent merge the rules instead.
func writeProjectAgentRules(sh shell.Shell, dir string, write agentRulesWriter) (results []agents.FileResult, notes []string) {
	results, notes, err := write(dir)
	if err != nil {
		sh.Warning(fmt.Sprintf("Did not write the Kool rules for coding agents: %v. To add them later, run kool agents install, or kool agents prompt for your coding agent to merge them.", err))
		return results, notes
	}

	var described []string
	skipped := false
	for _, r := range results {
		described = append(described, describeFile(r, false))
		skipped = skipped || r.Action == agents.ActionSkipped
	}

	if len(described) > 0 {
		progress(sh, fmt.Sprintf("Kool rules for coding agents: %s. %s; kool only changes its marked section. Skip with --%s.", strings.Join(described, "; "), rulesReaders, noAgentsMDFlag))
	}
	for _, note := range notes {
		progress(sh, "Note: "+note+".")
	}
	if skipped {
		sh.Warning("Some agent files were left alone (see above). To have your coding agent merge the Kool rules into them instead, run kool agents prompt and paste what it prints.")
	}

	return
}
