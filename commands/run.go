package commands

import (
	"encoding/json"
	"errors"
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/parser"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"path"
	"strings"

	"github.com/spf13/cobra"
)

// KoolRunFlags holds the flags for the run command
type KoolRunFlags struct {
	EnvVariables []string
	JSON         bool
}

// KoolRun holds handlers and functions to implement the run command logic
type KoolRun struct {
	DefaultKoolService
	Flags        *KoolRunFlags
	parser       parser.Parser
	env          environment.EnvStorage
	promptSelect shell.PromptSelect
	commands     []builder.Command
}

// ErrExtraArguments Extra arguments error
var ErrExtraArguments = errors.New("error: you cannot pass in extra arguments to multiple commands scripts")

// ErrKoolScriptNotFound means that the given script was not found
var ErrKoolScriptNotFound = errors.New("script was not found in any kool.yml file")

func AddKoolRun(root *cobra.Command) {
	var (
		run    = NewKoolRun()
		runCmd = NewRunCommand(run)
	)

	root.AddCommand(runCmd)

	SetRunUsageFunc(run, runCmd)
}

// NewKoolRun creates a new handler for run logic with default dependencies
func NewKoolRun() *KoolRun {
	return &KoolRun{
		*newDefaultKoolService(),
		&KoolRunFlags{[]string{}, false},
		parser.NewParser(),
		environment.NewEnvStorage(),
		shell.NewPromptSelect(),
		[]builder.Command{},
	}
}

// Execute runs the run logic with incoming arguments.
func (r *KoolRun) Execute(originalArgs []string) (err error) {
	// look for kool.yml on current working directory
	_ = r.parser.AddLookupPath(r.env.Get("PWD"))
	// look for kool.yml on kool folder within user home directory
	_ = r.parser.AddLookupPath(path.Join(r.env.Get("HOME"), "kool"))

	if len(originalArgs) == 0 {
		if r.Flags.JSON || r.Shell().IsJSONOutput() {
			return r.printScriptsJSON("")
		}
		r.shell.Info("\nAvailable scripts:\n")
		scripts := compListScripts("", r)
		for _, cmd := range scripts {
			r.shell.Info("	", cmd)
		}
		r.shell.Println("")
		err = errors.New("you must specify a script to run")
		return
	}
	defer func() {
		if err != nil && r.Shell().IsJSONOutput() {
			var reported shell.ReportedError
			if !errors.As(err, &reported) {
				r.emitJSONError(err.Error(), []string{})
				err = shell.ReportedError{Err: err}
			}
		}
	}()

	var (
		script = originalArgs[0]
		args   = originalArgs[1:]
	)

	if err = r.parseScript(script); err != nil {
		return
	}

	if len(r.commands) == 0 {
		r.emitJSONError("script not found", []string{})
		err = ErrKoolScriptNotFound
		if r.Shell().IsJSONOutput() {
			err = shell.ReportedError{Err: err}
		}
		return
	}

	if len(args) > 0 && len(r.commands) > 1 {
		err = ErrExtraArguments
		return
	}

	for _, command := range r.commands {
		if len(args) > 0 {
			command.AppendArgs(args...)
		}

		if err = r.Shell().Interactive(command); err != nil {
			return
		}
	}
	return
}

// NewRunCommand initializes new kool stop command
func NewRunCommand(run *KoolRun) (runCmd *cobra.Command) {
	runCmd = &cobra.Command{
		Use:   "run SCRIPT [--] [ARG...]",
		Short: "Run a script defined in kool.yml",
		Long: `Execute the specified SCRIPT, as defined in the kool.yml file.
A single-line SCRIPT can be run with optional arguments.`,
		Args: cobra.ArbitraryArgs,
		RunE: DefaultCommandRunFunction(run),
		ValidArgsFunction: func(cmd *cobra.Command, args []string, toComplete string) ([]string, cobra.ShellCompDirective) {
			if len(args) > 0 {
				return nil, cobra.ShellCompDirectiveDefault
			}

			return compListScripts(toComplete, run), cobra.ShellCompDirectiveDefault
		},
		DisableFlagsInUseLine: true,
	}

	runCmd.Flags().StringArrayVarP(&run.Flags.EnvVariables, "env", "e", []string{}, "Environment variables.")
	runCmd.Flags().BoolVar(&run.Flags.JSON, "json", false, "Output available scripts as JSON (use without script argument)")
	_ = runCmd.Flags().MarkHidden("json")

	// after a non-flag arg, stop parsing flags
	runCmd.Flags().SetInterspersed(false)

	return
}

// SetRunUsageFunc overrides usage function
func SetRunUsageFunc(run *KoolRun, runCmd *cobra.Command) {
	originalUsageText := runCmd.UsageString()
	runCmd.SetUsageFunc(getRunUsageFunc(run, originalUsageText))

	// kool run --help lists the scripts it can run; printed by the run
	// shell, as the usage with the scripts always was
	runCmd.SetHelpFunc(func(cmd *cobra.Command, _ []string) {
		scripts, _ := availableScripts(run)

		var help strings.Builder
		out := run.Shell().OutStream()
		renderHelp(cmd, &help, ui.StyleFor(out), helpWidth(out), helpSection{title: "Available scripts", lines: scripts})

		run.Shell().Println(strings.TrimRight(help.String(), "\n"))
	})
}

func (r *KoolRun) emitJSONError(errorMsg string, suggestions []string) {
	if !r.Shell().IsJSONOutput() {
		return
	}
	payload := map[string]interface{}{
		"error":       errorMsg,
		"suggestions": suggestions,
	}
	errPayload, _ := json.Marshal(payload)
	_, _ = fmt.Fprintln(r.Shell().ErrStream(), string(errPayload))
}

func (r *KoolRun) parseScript(script string) (err error) {
	var (
		originalEnvs     = make(map[string]string)
		similarIsCorrect string
		chosenSimilar    string
	)

	for _, envVar := range r.Flags.EnvVariables {
		pair := strings.SplitN(envVar, "=", 2)
		originalEnvs[pair[0]] = r.env.Get(pair[0])
		r.env.Set(pair[0], pair[1])
	}

	defer func() {
		for k, v := range originalEnvs {
			r.env.Set(k, v)
		}
	}()

	if r.commands, err = r.parser.Parse(script); err != nil {
		if parser.IsPossibleTypoError(err) && r.Shell().IsJSONOutput() {
			r.emitJSONError("script not found", err.(*parser.ErrPossibleTypo).Similars())
			err = ErrKoolScriptNotFound
			err = shell.ReportedError{Err: err}
			return
		}

		if parser.IsPossibleTypoError(err) && r.Shell().IsTerminal() {
			var promptError error

			similarIsCorrect, promptError = r.promptSelect.Ask(err.Error(), []string{"Yes", "No"})

			if promptError != nil {
				err = promptError
				return
			}

			if similarIsCorrect != "Yes" {
				err = ErrKoolScriptNotFound
				return
			}

			if possibleScripts := err.(*parser.ErrPossibleTypo).Similars(); len(possibleScripts) == 1 {
				chosenSimilar = possibleScripts[0]
			} else {
				chosenSimilar, promptError = r.promptSelect.Ask("which one did you mean?", possibleScripts)

				if promptError != nil {
					err = promptError
					return
				}
			}

			r.commands, err = r.parser.Parse(chosenSimilar)
			return
		}

		if parser.IsMultipleDefinedScriptError(err) {
			r.Shell().Warning("Attention: the script was found in more than one kool.yml file")
			err = nil
		}
	}

	return
}

func getRunUsageFunc(run *KoolRun, originalUsageText string) func(*cobra.Command) error {
	return func(cmd *cobra.Command) (err error) {
		var sb strings.Builder

		scripts, ok := availableScripts(run)
		if !ok {
			return
		}

		sb.WriteString(originalUsageText)
		sb.WriteString("\n")
		sb.WriteString("Available Scripts:\n")

		for _, script := range scripts {
			sb.WriteString("  ")
			sb.WriteString(script)
			sb.WriteString("\n")
		}

		run.Shell().Println(sb.String())
		return
	}
}

// availableScripts lists the scripts of the kool.yml files in reach: the
// project's and the one in ~/kool; false when they cannot be read
func availableScripts(run *KoolRun) (scripts []string, ok bool) {
	var parseErr error

	// look for kool.yml on current working directory
	_ = run.parser.AddLookupPath(run.env.Get("PWD"))
	// look for kool.yml on kool folder within user home directory
	_ = run.parser.AddLookupPath(path.Join(run.env.Get("HOME"), "kool"))

	if scripts, parseErr = run.parser.ParseAvailableScripts(""); parseErr != nil {
		if run.env.IsTrue("KOOL_VERBOSE") {
			run.Shell().Println("$ got an error trying to add available scripts to command usage template; error:", parseErr.Error())
		}
		return nil, false
	}

	return scripts, true
}

func compListScripts(toComplete string, run *KoolRun) (scripts []string) {
	var err error
	// look for kool.yml on current working directory
	_ = run.parser.AddLookupPath(run.env.Get("PWD"))
	// look for kool.yml on kool folder within user home directory
	_ = run.parser.AddLookupPath(path.Join(run.env.Get("HOME"), "kool"))

	if scripts, err = run.parser.ParseAvailableScripts(toComplete); err != nil {
		return nil
	}

	return
}

func (r *KoolRun) printScriptsJSON(filter string) (err error) {
	var details []parser.ScriptDetail
	if details, err = r.parser.ParseAvailableScriptsDetails(filter); err != nil {
		return
	}

	if details == nil {
		details = []parser.ScriptDetail{}
	}

	for i := range details {
		if details[i].Comments == nil {
			details[i].Comments = []string{}
		}
		if details[i].Commands == nil {
			details[i].Commands = []string{}
		}
	}

	var payload []byte
	if payload, err = json.Marshal(details); err != nil {
		return
	}

	r.Shell().Println(string(payload))
	return nil
}
