package commands

import (
	"encoding/json"
	"fmt"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"strings"
)

// printJSONResult prints a command's result as one line of JSON on stdout,
// for --output json (or kool cloud --json); a failure is the JSON error
// object main prints on stderr instead
func printJSONResult(sh shell.Shell, result any) error {
	encoded, err := json.Marshal(result)
	if err != nil {
		return err
	}

	sh.Println(string(encoded))
	return nil
}

// progress prints a progress line: on stdout as text, on stderr in JSON
// output mode, so that stdout carries only the JSON result. Its parts are
// joined with spaces in both modes, as Println does.
func progress(sh shell.Shell, out ...interface{}) {
	if sh.IsJSONOutput() {
		sh.Info(strings.TrimSuffix(fmt.Sprintln(out...), "\n"))
		return
	}

	sh.Println(out...)
}

// animateWaits tells whether a wait may show a spinner: both stdout and
// stderr are terminals (ui.AnimationEnabled), and --verbose does not print
// request traces on stderr, where the spinner draws
func animateWaits(sh shell.Shell) bool {
	return ui.AnimationEnabled(sh.OutStream(), sh.ErrStream()) && !environment.NewEnvStorage().IsTrue("KOOL_VERBOSE")
}

// progressWriter writes each line written to it as a progress line
type progressWriter struct {
	sh shell.Shell
}

func (w progressWriter) Write(p []byte) (int, error) {
	for _, line := range strings.Split(strings.TrimSuffix(string(p), "\n"), "\n") {
		progress(w.sh, line)
	}

	return len(p), nil
}

// startStep shows a wait of a command: a spinner on stderr while it lasts,
// in a terminal only, then one outcome line ("✓ Deploy created") where the
// command's progress lines go (stdout, or stderr with --output json).
// Without a terminal only the outcome line is printed: no escape codes, no
// redraws.
func startStep(sh shell.Shell, text string) *ui.Step {
	opts := ui.StepOptionsFor(progressWriter{sh}, sh.OutStream(), sh.ErrStream())
	if opts.Animate && !animateWaits(sh) {
		opts.Animate = false
	}

	// the symbol is colored as the stream its line goes to may be: stdout,
	// or stderr with --output json, whose Info lines are neutral
	opts.Style = ui.StyleFor(sh.OutStream())
	if sh.IsJSONOutput() {
		opts.Style = ui.StyleFor(sh.ErrStream())
	}

	return ui.StartStep(opts, text)
}

// startWait shows the wait of a command that prints nothing of its own
// until Kool.dev Cloud answers (credentials, a list): a spinner on stderr,
// in a terminal only. The caller ends it with Stop, which leaves no line,
// before printing anything: a stream of logs, an interactive session, a
// table. A variable so tests can see the spinner stop in time.
var startWait = startStep
