package commands

import (
	"encoding/json"
	"kool-dev/kool/core/shell"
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
// output mode, so that stdout carries only the JSON result
func progress(sh shell.Shell, out ...interface{}) {
	if sh.IsJSONOutput() {
		sh.Info(out...)
		return
	}

	sh.Println(out...)
}
