package shell

import (
	"bytes"
	"errors"
	"fmt"
	"kool-dev/kool/core/ui"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/gookit/color"
)

// fieldedErr carries fields of its own, as an API error does
type fieldedErr struct {
	msg    string
	fields map[string]any
}

func (e fieldedErr) Error() string               { return e.msg }
func (e fieldedErr) ErrorFields() map[string]any { return e.fields }

// usageErr carries text details, as a usage error does
type usageErr struct{ error }

func (usageErr) TextDetails() []ErrorDetail {
	return []ErrorDetail{
		{Label: "Usage", Value: "kool cloud logs [OPTIONS] SERVICE"},
		{Label: "Help", Value: "kool cloud logs --help", Copyable: true},
	}
}

func TestErrorText(t *testing.T) {
	plain, symbols := ui.NewStyle(false), ui.SymbolsFor(true)

	deployFailed := FieldsError{
		Err: fmt.Errorf("%w\nLogs available at: https://cloud.example.test/deploys/42", errors.New(
			"deploy failed: container app exited with code 1\n"+
				"Hint: Check the app logs: kool cloud logs app\n"+
				"Error code: app-crashloop (how to fix it: https://kool.dev/docs/errors/app-crashloop)")),
		Fields: map[string]string{
			"code":     "app-crashloop",
			"hint":     "Check the app logs: kool cloud logs app",
			"docs_url": "https://kool.dev/docs/errors/app-crashloop",
			"logs_url": "https://cloud.example.test/deploys/42",
		},
	}

	cases := []struct {
		name string
		err  error
		want string
	}{
		{
			name: "a plain error is its headline",
			err:  errors.New("missing deploy domain"),
			want: "✗ missing deploy domain\n",
		},
		{
			name: "a failure with fields: details instead of the lines repeating them, the hint last",
			err:  deployFailed,
			want: "✗ deploy failed: container app exited with code 1\n" +
				"  Logs:  https://cloud.example.test/deploys/42\n" +
				"  Docs:  https://kool.dev/docs/errors/app-crashloop   (app-crashloop)\n" +
				"  Hint:  Check the app logs: kool cloud logs app\n",
		},
		{
			name: "an API error: its status line is the headline, the rest of its message follows",
			err: fieldedErr{
				msg:    "\n403 - This token cannot deploy\nKool.dev Cloud needs kool CLI 3.12.0 or later (this is 3.0.0).\nHint: Ask for a token with the deploy permission\nError code: token-scope\n",
				fields: map[string]any{"code": "token-scope", "hint": "Ask for a token with the deploy permission", "http_status": 403},
			},
			want: "✗ 403 - This token cannot deploy\n" +
				"  Kool.dev Cloud needs kool CLI 3.12.0 or later (this is 3.0.0).\n" +
				"  Code:  token-scope\n" +
				"  Hint:  Ask for a token with the deploy permission\n",
		},
		{
			name: "a hint line that is not the error's hint stays in the message",
			err:  errors.New("build failed\nHint: run it again"),
			want: "✗ build failed\n  Hint: run it again\n",
		},
		{
			name: "logs named only in the message become the Logs detail",
			err:  errors.New("deploy timed out\nLogs available at: https://cloud.example.test/deploys/7"),
			want: "✗ deploy timed out\n  Logs:  https://cloud.example.test/deploys/7\n",
		},
		{
			name: "several paragraphs keep their blank lines, and the details are one more",
			err:  usageErr{errors.New("unknown command \"deplyo\" for \"kool cloud\"\n\nDid you mean this?\n\tdeploy")},
			want: "✗ unknown command \"deplyo\" for \"kool cloud\"\n" +
				"\n" +
				"  Did you mean this?\n" +
				"  \tdeploy\n" +
				"\n" +
				"  Usage:  kool cloud logs [OPTIONS] SERVICE\n" +
				"  Help:   kool cloud logs --help\n",
		},
		{
			name: "text details of a wrapped error",
			err:  fmt.Errorf("wrapped: %w", usageErr{errors.New("accepts 1 arg(s), received 0")}),
			want: "✗ wrapped: accepts 1 arg(s), received 0\n" +
				"  Usage:  kool cloud logs [OPTIONS] SERVICE\n" +
				"  Help:   kool cloud logs --help\n",
		},
		{
			name: "an empty error says nothing",
			err:  errors.New(" \n"),
			want: "",
		},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := errorText(c.err, symbols, plain); got != c.want {
				t.Errorf("unexpected text:\n%s\nwant:\n%s", got, c.want)
			}
		})
	}
}

func TestErrorTextColorsTheSymbolAndWhatToCopy(t *testing.T) {
	err := FieldsError{
		Err:    errors.New("deploy failed"),
		Fields: map[string]string{"logs_url": "https://cloud.example.test/deploys/42", "docs_url": "https://kool.dev/docs/errors/x", "code": "x", "hint": "Try again"},
	}

	got := errorText(err, ui.SymbolsFor(false), ui.NewStyle(true))
	want := "\x1b[31mx\x1b[0m deploy failed\n" +
		"  Logs:  \x1b[36mhttps://cloud.example.test/deploys/42\x1b[0m\n" +
		"  Docs:  \x1b[36mhttps://kool.dev/docs/errors/x\x1b[0m   (x)\n" +
		"  Hint:  Try again\n"

	if got != want {
		t.Errorf("unexpected colors:\n%q\nwant:\n%q", got, want)
	}
}

func TestErrorGoesToStderrInText(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "")

	var out, errOut bytes.Buffer
	s := NewShell()
	s.SetOutStream(&out)
	s.SetErrStream(&errOut)

	s.Error(FieldsError{Err: errors.New("deploy failed"), Fields: map[string]string{"hint": "Try again"}})

	if out.Len() != 0 {
		t.Errorf("stdout must stay empty, got %q", out.String())
	}
	if want := ui.DefaultSymbols().Failure + " deploy failed\n  Hint:  Try again\n"; errOut.String() != want {
		t.Errorf("expected %q on stderr, got %q", want, errOut.String())
	}
}

func TestErrorColorFollowsStderr(t *testing.T) {
	for _, key := range []string{"NO_COLOR", "TERM", "KOOL_OUTPUT"} {
		t.Setenv(key, "")
		_ = os.Unsetenv(key)
	}
	previous := color.Enable
	color.Enable = true
	t.Cleanup(func() { color.Enable = previous })

	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = terminal.Close() }()

	// stdout a terminal, stderr piped: no color on stderr
	var errOut bytes.Buffer
	s := NewShell()
	s.SetOutStream(terminal)
	s.SetErrStream(&errOut)
	s.Error(errors.New("broken"))
	if strings.Contains(errOut.String(), "\x1b") {
		t.Errorf("no color on a piped stderr, got %q", errOut.String())
	}

	// stderr a terminal, stdout piped: the symbol is red
	d := NewShell().(*DefaultShell)
	d.SetOutStream(&bytes.Buffer{})
	d.SetErrStream(terminal)
	if !d.useErrorColor() {
		t.Error("expected color for an error on a terminal")
	}
}

func TestErrorJSONObjectUnchanged(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")

	var out, errOut bytes.Buffer
	s := NewShell()
	s.SetOutStream(&out)
	s.SetErrStream(&errOut)

	s.Error(usageErr{errors.New("accepts 1 arg(s), received 0")})

	if out.Len() != 0 {
		t.Errorf("stdout must stay empty, got %q", out.String())
	}
	if want := "{\"error\":\"accepts 1 arg(s), received 0\",\"suggestions\":[]}\n"; errOut.String() != want {
		t.Errorf("the text details must stay out of the JSON object: got %q", errOut.String())
	}
}
