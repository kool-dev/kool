package cloud

import (
	"errors"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/shell"
	"os/exec"
	"strings"
	"testing"
)

// exitErrorOf runs a shell snippet and returns its *exec.ExitError
func exitErrorOf(t *testing.T, script string) error {
	t.Helper()

	err := exec.Command("sh", "-c", script).Run()

	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		t.Fatalf("expected an exit error from %q; got %v", script, err)
	}

	return err
}

func TestExitCode(t *testing.T) {
	if code := exitCode(exitErrorOf(t, "exit 3")); code != 3 {
		t.Errorf("expected exit code 3; got %d", code)
	}

	// ended by a signal: 128 + the signal, as a shell reports it
	if code := exitCode(exitErrorOf(t, "kill -INT $$")); code != 130 {
		t.Errorf("expected exit code 130 for SIGINT; got %d", code)
	}

	if code := exitCode(exitErrorOf(t, "kill -TERM $$")); code != 143 {
		t.Errorf("expected exit code 143 for SIGTERM; got %d", code)
	}

	if code := exitCode(errors.New("not a process")); code != 0 {
		t.Errorf("expected exit code 0 when unknown; got %d", code)
	}
}

func TestIsCancelExitCode(t *testing.T) {
	for code, cancel := range map[int]bool{0: false, 1: false, 2: false, 130: true, 137: false, 143: true} {
		if IsCancelExitCode(code) != cancel {
			t.Errorf("IsCancelExitCode(%d) should be %v", code, cancel)
		}
	}
}

func TestRunBuildStep(t *testing.T) {
	sh := &shell.FakeShell{}

	if err := runBuildStep(sh, BuildStepBuild, "app", &builder.FakeCommand{MockCmd: "docker"}); err != nil {
		t.Errorf("unexpected error for a successful step: %v", err)
	}

	// a failed step names itself, the service and the exit code
	err := runBuildStep(sh, BuildStepBuild, "app", &builder.FakeCommand{MockCmd: "docker", MockInteractiveError: exitErrorOf(t, "exit 1")})

	var stepErr *BuildStepError
	if !errors.As(err, &stepErr) {
		t.Fatalf("expected a BuildStepError; got %v", err)
	}

	if stepErr.Step != "build" || stepErr.Service != "app" || stepErr.ExitCode != 1 || stepErr.Cancelled {
		t.Errorf("unexpected step error: %+v", stepErr)
	}

	if err.Error() != "docker build of service 'app' failed with exit code 1: exit status 1" {
		t.Errorf("unexpected step error message: %q", err.Error())
	}

	// docker ended by Ctrl-C is a cancelled step
	err = runBuildStep(sh, BuildStepPush, "worker", &builder.FakeCommand{MockCmd: "docker", MockInteractiveError: exitErrorOf(t, "kill -INT $$")})

	if !errors.As(err, &stepErr) || !stepErr.Cancelled || stepErr.ExitCode != 130 || stepErr.Step != "push" {
		t.Fatalf("expected a cancelled push step; got %+v", err)
	}

	if !strings.Contains(err.Error(), "interrupted during docker push of service 'worker'") {
		t.Errorf("unexpected cancelled step message: %q", err.Error())
	}

	// a failure with no exit code still says which step failed
	err = runBuildStep(sh, BuildStepBuild, "app", &builder.FakeCommand{MockCmd: "docker", MockInteractiveError: errors.New("docker not found")})

	if err.Error() != "docker build of service 'app' failed: docker not found" {
		t.Errorf("unexpected step error message: %q", err.Error())
	}
}
