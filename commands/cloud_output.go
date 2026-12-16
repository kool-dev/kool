package commands

import (
	"encoding/json"
	"fmt"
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

	// the symbol is colored where text output goes; with --output json the
	// shell colors its diagnostics itself
	opts.Style = ui.NewStyle(false)
	if !sh.IsJSONOutput() {
		opts.Style = ui.StyleFor(sh.OutStream())
	}

	return ui.StartStep(opts, text)
}
