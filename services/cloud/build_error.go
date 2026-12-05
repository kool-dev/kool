package cloud

import (
	"errors"
	"fmt"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/shell"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
)

// Build steps of a deploy image, as reported to Kool.dev Cloud
const (
	BuildStepBuild = "build"
	BuildStepLogin = "login"
	BuildStepPush  = "push"
)

// BuildStepError is a failed (or interrupted) step of building and pushing
// the image of a service for a deploy
type BuildStepError struct {
	Step      string
	Service   string
	ExitCode  int // 0 when unknown
	Cancelled bool
	Err       error
}

// Error tells which step of which service failed, and how it exited
func (e *BuildStepError) Error() string {
	if e.Cancelled {
		return fmt.Sprintf("interrupted during docker %s of service '%s'", e.Step, e.Service)
	}

	msg := fmt.Sprintf("docker %s of service '%s' failed", e.Step, e.Service)
	if e.ExitCode != 0 {
		msg += fmt.Sprintf(" with exit code %d", e.ExitCode)
	}

	return msg + ": " + e.Err.Error()
}

// Unwrap returns the step's own error
func (e *BuildStepError) Unwrap() error {
	return e.Err
}

// IsCancelExitCode tells whether a process ended by Ctrl-C (SIGINT, 130) or
// SIGTERM (143), following the shell's convention of 128 plus the signal
func IsCancelExitCode(code int) bool {
	return code == 130 || code == 143
}

// exitCode is the exit code of a failed command; one ended by a signal
// gets 128 plus the signal, as a shell reports it. 0 when unknown.
func exitCode(err error) int {
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return 0
	}

	if status, isWaitStatus := exitErr.Sys().(syscall.WaitStatus); isWaitStatus && status.Signaled() {
		return 128 + int(status.Signal())
	}

	return exitErr.ExitCode()
}

// runBuildStep runs one step attached to the terminal, telling a failure
// from an interruption: Ctrl-C reaches docker too, which may exit with a
// code of its own, so a signal received while it ran counts as well
func runBuildStep(sh shell.Shell, step, service string, cmd builder.Command) error {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	err := sh.Interactive(cmd)
	signal.Stop(interrupted)

	if err == nil {
		return nil
	}

	stepErr := &BuildStepError{Step: step, Service: service, ExitCode: exitCode(err), Err: err}

	select {
	case <-interrupted:
		stepErr.Cancelled = true
	default:
		stepErr.Cancelled = IsCancelExitCode(stepErr.ExitCode)
	}

	return stepErr
}
