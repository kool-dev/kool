package commands

import (
	"bytes"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"strings"
	"testing"
)

// runUsageCase runs kool with args, as main does, from a clean output mode
func runUsageCase(t *testing.T, env string, args ...string) (cobraOut string, output string, err error) {
	t.Helper()

	t.Setenv("KOOL_OUTPUT", env)
	t.Setenv("KOOL_API_TOKEN", "")
	t.Setenv("KOOL_DEPLOY_DOMAIN", "")

	root, out := newHelpTestRoot(t, args...)
	err = executeRoot(root, args)

	return out.String(), environment.NewEnvStorage().Get("KOOL_OUTPUT"), err
}

func TestUsageErrorsCarryTheUsage(t *testing.T) {
	cases := []struct {
		name    string
		args    []string
		message string
		usage   string
		help    string
	}{
		{"unknown flag", []string{"cloud", "deploy", "--bogus"}, "unknown flag: --bogus", "kool cloud deploy [flags]", "kool cloud deploy --help"},
		{"unknown flag at the root", []string{"--bogus"}, "unknown flag: --bogus", "kool <command> [flags]", "kool --help"},
		{"missing argument", []string{"cloud", "logs"}, "accepts 1 arg(s), received 0", "kool cloud logs [OPTIONS] SERVICE", "kool cloud logs --help"},
		{"too many arguments", []string{"cloud", "db", "secret", "a", "b"}, "accepts 1 arg(s), received 2", "kool cloud db secret ID|NAME [flags]", "kool cloud db secret --help"},
		{"an argument check of the command's own", []string{"cloud", "tunnel", "a", "b"}, "expected one SERVICE, got 2 arguments", "kool cloud tunnel [SERVICE] [--database ID|NAME] [flags]", "kool cloud tunnel --help"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cobraOut, _, err := runUsageCase(t, "", c.args...)

			var usage *usageError
			if !errors.As(err, &usage) || err.Error() != c.message {
				t.Fatalf("expected the usage error %q, got %T %v", c.message, err, err)
			}
			if cobraOut != "" {
				t.Errorf("cobra must print nothing itself, got %q", cobraOut)
			}

			want := ui.DefaultSymbols().Failure + " " + c.message + "\n  Usage:  " + c.usage + "\n  Help:   " + c.help + "\n"
			if text := errorTextOf(t, err); text != want {
				t.Errorf("unexpected text:\n%s\nwant:\n%s", text, want)
			}
		})
	}
}

func TestRuntimeErrorsAreNoUsageErrors(t *testing.T) {
	// past the flags and the arguments, an error is the command's own
	_, _, err := runUsageCase(t, "", "cloud", "logs", "app")

	var usage *usageError
	if err == nil || errors.As(err, &usage) {
		t.Fatalf("expected a plain error, got %T %v", err, err)
	}
	if text := errorTextOf(t, err); strings.Contains(text, "Usage:") {
		t.Errorf("a runtime error carries no usage, got %q", text)
	}
}

func TestUsageErrorsUnderJSON(t *testing.T) {
	cases := []struct {
		name string
		env  string
		args []string
		json bool
	}{
		{"--json after the bad flag", "", []string{"cloud", "deploy", "--bogus", "--json"}, true},
		{"--json before the bad flag", "", []string{"cloud", "deploy", "--json", "--bogus"}, true},
		{"--output json", "", []string{"cloud", "deploy", "--bogus", "--output", "json"}, true},
		{"--output=json", "", []string{"cloud", "logs", "--output=json"}, true},
		{"a missing argument with --json", "", []string{"cloud", "logs", "--json"}, true},
		{"KOOL_OUTPUT=json", "json", []string{"cloud", "logs"}, true},
		{"--output text wins over KOOL_OUTPUT=json", "json", []string{"cloud", "deploy", "--bogus", "--output", "text"}, false},
		{"--json given to the remote command of exec", "", []string{"cloud", "exec", "--bogus", "app", "--", "cmd", "--json"}, false},
		{"--json given to the remote command of exec, without --", "", []string{"cloud", "exec", "--bogus", "app", "echo", "--json"}, false},
		{"--json of exec before its service, past a flag value", "", []string{"cloud", "exec", "-c", "worker", "--bogus", "--json", "app"}, true},
		{"--output given to a kool run script", "", []string{"run", "--bogus", "script", "--output", "json"}, false},
		{"--json given to a kool run script", "", []string{"run", "--bogus", "script", "--json"}, false},
		{"--json before a later parse error", "", []string{"cloud", "deploy", "--bogus", "--json", "--help=bad"}, true},
		{"--output text before a bad --json", "json", []string{"cloud", "logs", "--output", "text", "--json=invalid"}, false},
		{"--json parsed by cobra before the bad flag", "", []string{"--output", "json", "cloud", "deploy", "--json", "--bogus"}, true},
		{"--json as the value of exec's --container", "", []string{"cloud", "exec", "--container", "--json"}, false},
		{"--json as the value of --token", "", []string{"cloud", "logs", "--token", "--json"}, false},
		{"a later --json=false wins over an earlier --json", "", []string{"cloud", "logs", "--json", "--bogus", "--json=false", "--output", "text"}, false},
		{"--output after a cluster of shorthands taking a value", "", []string{"exec", "-de", "KEY=value", "--bogus", "--output", "json", "app", "echo"}, true},
		{"a cluster of shorthands with its value inline", "", []string{"exec", "-deKEY=value", "--bogus", "--output", "json", "app", "echo"}, true},
		{"no --json on a command without it", "", []string{"start", "--json"}, false},
		{"text", "", []string{"cloud", "deploy", "--bogus"}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cobraOut, mode, err := runUsageCase(t, c.env, c.args...)

			var usage *usageError
			if !errors.As(err, &usage) {
				t.Fatalf("expected a usage error, got %T %v", err, err)
			}
			if cobraOut != "" {
				t.Errorf("cobra must print nothing itself, got %q", cobraOut)
			}
			if (mode == "json") != c.json {
				t.Fatalf("expected JSON output %v, got KOOL_OUTPUT=%q", c.json, mode)
			}

			if c.json {
				var errOut bytes.Buffer
				sh := shell.NewShell()
				sh.SetOutStream(&bytes.Buffer{})
				sh.SetErrStream(&errOut)
				sh.Error(err)

				want := `{"error":"` + err.Error() + `","suggestions":[]}` + "\n"
				if errOut.String() != want {
					t.Errorf("expected the JSON error object %q, got %q", want, errOut.String())
				}
			}
		})
	}
}
