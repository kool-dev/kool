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

// agentRulesWriter writes the Kool rules for coding agents into a project
type agentRulesWriter func(dir string) ([]agents.FileResult, error)

// writeEmbeddedAgentRules writes the rules embedded in this kool binary
func writeEmbeddedAgentRules(dir string) (results []agents.FileResult, err error) {
	var rules []byte
	if rules, err = agents.EmbeddedRules(); err != nil {
		return
	}

	return agents.WriteProjectRules(dir, rules)
}

// addNoAgentsMDFlag adds the flag that skips writing the rules
func addNoAgentsMDFlag(cmd *cobra.Command, skip *bool) {
	cmd.Flags().BoolVar(skip, noAgentsMDFlag, false, "Don't write the Kool rules for coding agents into AGENTS.md and CLAUDE.md")
}

// writeProjectAgentRules writes the Kool rules into dir and says so in one
// line. A failure is only a warning: the command's own work is done.
func writeProjectAgentRules(sh shell.Shell, dir string, write agentRulesWriter) (results []agents.FileResult) {
	results, err := write(dir)
	if err != nil {
		sh.Warning(fmt.Sprintf("Did not write the Kool rules for coding agents: %v. To add them later, run kool agents install.", err))
		return nil
	}

	var changed []string
	for _, r := range results {
		switch r.Action {
		case agents.ActionCreate:
			changed = append(changed, r.Path+" (created)")
		case agents.ActionUpdate:
			changed = append(changed, r.Path+" (updated)")
		}
	}

	if len(changed) == 0 {
		progress(sh, "The Kool rules for coding agents in AGENTS.md are up to date.")
		return
	}

	progress(sh, fmt.Sprintf("Wrote the Kool rules for coding agents: %s. Skip with --%s.", strings.Join(changed, ", "), noAgentsMDFlag))
	return
}
