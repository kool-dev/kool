package shell

import (
	"os"

	"github.com/AlecAivazis/survey/v2"
	"github.com/AlecAivazis/survey/v2/terminal"
)

// PromptPassword asks for a value without showing what is typed
type PromptPassword interface {
	Password(question string) (string, error)
}

// DefaultPromptPassword asks in the terminal
type DefaultPromptPassword struct{}

// NewPromptPassword creates a new password prompt
func NewPromptPassword() PromptPassword {
	return &DefaultPromptPassword{}
}

// Password asks for a value without showing what is typed. It asks on stderr:
// stdout is for the command's result, which may be JSON or go to a file.
func (p *DefaultPromptPassword) Password(question string) (value string, err error) {
	stdio := survey.WithStdio(os.Stdin, os.Stderr, os.Stderr)
	if err = survey.AskOne(&survey.Password{Message: question}, &value, stdio); err == terminal.InterruptErr {
		err = ErrUserCancelled
	}
	return
}
