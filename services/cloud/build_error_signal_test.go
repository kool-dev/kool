//go:build !windows

package cloud

import (
	"errors"
	"os"
	"syscall"
	"testing"
	"time"
)

// interruptSelf sends sig to this process, as Ctrl-C or kill would, and
// waits for it to be delivered
func interruptSelf(t *testing.T, sig syscall.Signal) {
	t.Helper()

	if err := syscall.Kill(os.Getpid(), sig); err != nil {
		t.Fatalf("failed to signal self: %v", err)
	}

	time.Sleep(100 * time.Millisecond)
}

func TestWatchBuildStepSignalCancels(t *testing.T) {
	// docker handled Ctrl-C and exited 0: still cancelled, never a success
	err := watchBuildStep(BuildStepBuild, "app", func() error {
		interruptSelf(t, syscall.SIGINT)
		return nil
	})

	var stepErr *BuildStepError
	if !errors.As(err, &stepErr) || !stepErr.Cancelled || stepErr.Signal != syscall.SIGINT {
		t.Fatalf("expected a step cancelled by SIGINT; got %#v", err)
	}

	if stepErr.CancelExitCode() != 130 {
		t.Errorf("expected exit code 130; got %d", stepErr.CancelExitCode())
	}

	// SIGTERM, with docker exiting a code of its own: the CLI exits as the signal
	err = watchBuildStep(BuildStepPush, "app", func() error {
		interruptSelf(t, syscall.SIGTERM)
		return errors.New("exit status 1")
	})

	if !errors.As(err, &stepErr) || !stepErr.Cancelled || stepErr.Signal != syscall.SIGTERM {
		t.Fatalf("expected a step cancelled by SIGTERM; got %#v", err)
	}

	if stepErr.CancelExitCode() != 143 {
		t.Errorf("expected exit code 143; got %d", stepErr.CancelExitCode())
	}
}
