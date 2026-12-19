package main

import (
	"errors"
	"log"
	"os"

	"kool-dev/kool/commands"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
)

func main() {
	log.SetFlags(log.Ldate | log.Ltime | log.Lmicroseconds)

	if err := commands.Execute(); err != nil {
		// on stderr: one JSON object with --output json, else the error
		// and its details in text
		shell.NewShell().Error(err)
		code := 1
		var ex shell.ErrExitable
		if errors.As(err, &ex) {
			code = ex.Code
		}
		environment.CleanupWorkspace()
		os.Exit(code)
	}

	environment.CleanupWorkspace()
	os.Exit(0)
}
