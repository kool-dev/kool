package commands

import (
	"fmt"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"strings"
	"testing"
)

func TestPrintConfigWarnings(t *testing.T) {
	fake := fakeKoolDeploy("")

	fake.printConfigWarnings(nil)

	if fake.shell.(*shell.FakeShell).CalledWarning {
		t.Error("should print nothing without warnings")
	}

	fake.printConfigWarnings([]api.ConfigIssue{
		{Severity: "warning", Path: "services.app.crons", Message: "`crons` is ignored.", Hint: "Did you mean `cron`?", File: "kool.cloud.yml", Line: 9, Column: 5},
	})

	out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	for _, expected := range []string{"1 warning(s)", "kool.cloud.yml:9:5 services.app.crons", "hint: Did you mean `cron`?"} {
		if !strings.Contains(out, expected) {
			t.Errorf("expected %q in the warning output, got:\n%s", expected, out)
		}
	}
}

func TestLoadAndValidateConfigPrintsLocalWarnings(t *testing.T) {
	fake := fakeKoolDeploy("")

	tmpDir := t.TempDir()
	fake.env.Set("PWD", tmpDir)

	mockConfig(tmpDir, t, []byte("services:\n  foo:\n    image: bar\nservice:\n  baz: {}\n"))

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if fake.shell.(*shell.FakeShell).CalledWarning {
		t.Error("local warnings wait for the panel's answer, which may report them itself")
	}

	fake.printLocalWarnings()

	out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	if !strings.Contains(out, "kool.cloud.yml:4:1: `service` is not a kool.cloud.yml key and is ignored") {
		t.Errorf("expected the local warning, got: %s", out)
	}
}
