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
	ExitCode  int       // 0 when unknown
	Signal    os.Signal // the signal the CLI received while the step ran, if any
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

// CancelExitCode is the exit code of a cancelled build: the shell's 128
// plus the signal received, or 130 (Ctrl-C) when it is not known
func (e *BuildStepError) CancelExitCode() int {
	if s, isSyscall := e.Signal.(syscall.Signal); isSyscall {
		return 128 + int(s)
	}

	if IsCancelExitCode(e.ExitCode) {
		return e.ExitCode
	}

	return 130
}

// runBuildStep runs one step attached to the terminal
func runBuildStep(sh shell.Shell, step, service string, cmd builder.Command) error {
	return watchBuildStep(step, service, func() error {
		return sh.Interactive(cmd)
	})
}

// watchBuildStep runs one step, telling a failure from an interruption:
// Ctrl-C reaches docker too, which may exit with a code of its own (or even
// succeed), so a signal received while it ran cancels the step either way.
// While it runs, the signal does not end the CLI, so the cancel is reported.
func watchBuildStep(step, service string, run func() error) error {
	interrupted := make(chan os.Signal, 1)
	signal.Notify(interrupted, os.Interrupt, syscall.SIGTERM)
	err := run()
	signal.Stop(interrupted)

	var received os.Signal
	select {
	case received = <-interrupted:
	default:
	}

	if err == nil && received == nil {
		return nil
	}

	if err == nil {
		err = fmt.Errorf("interrupted by %s", received)
	}

	stepErr := &BuildStepError{Step: step, Service: service, ExitCode: exitCode(err), Signal: received, Err: err}
	stepErr.Cancelled = received != nil || IsCancelExitCode(stepErr.ExitCode)

	return stepErr
}
