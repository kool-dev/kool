package shell

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/creack/pty"
	"github.com/gookit/color"
)

// colorTestEnv sets the variables that decide color for the test: none set
// but the given ones, restoring them afterwards
func colorTestEnv(t *testing.T, env map[string]string) {
	t.Helper()

	previous := color.Enable
	color.Enable = true
	t.Cleanup(func() { color.Enable = previous })

	for _, key := range []string{"NO_COLOR", "CLICOLOR_FORCE", "TERM", "KOOL_OUTPUT"} {
		t.Setenv(key, "")
		if err := os.Unsetenv(key); err != nil {
			t.Fatal(err)
		}
	}

	for key, value := range env {
		t.Setenv(key, value)
	}
}

func TestInfoIsNeutralOnATerminal(t *testing.T) {
	colorTestEnv(t, map[string]string{"TERM": "xterm-256color"})

	master, terminal, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = master.Close() }()
	defer func() { _ = terminal.Close() }()

	s := NewShell().(*DefaultShell)
	s.SetOutStream(terminal)

	if !s.useColor() {
		t.Fatal("expected color on a terminal")
	}

	var out bytes.Buffer
	s.outStream = &out

	s.Info("Load and validate config files...")
	if got := out.String(); got != "Load and validate config files...\n" {
		t.Errorf("Info must not color neutral progress, got %q", got)
	}

	out.Reset()
	s.Info("Logs available at: ", s.Copyable("https://cloud.example.test/deploys/42"))
	if got := out.String(); got != "Logs available at: \x1b[36mhttps://cloud.example.test/deploys/42\x1b[0m\n" {
		t.Errorf("expected only the URL in cyan, got %q", got)
	}

	out.Reset()
	s.Warning("slow")
	s.Success("done")
	if got := out.String(); got != "\x1b[33mslow\x1b[0m\n\x1b[32mdone\x1b[0m\n" {
		t.Errorf("expected a yellow warning and a green success, got %q", got)
	}
}

func TestColorForcedWithoutATerminal(t *testing.T) {
	cases := []struct {
		name  string
		env   map[string]string
		color bool
	}{
		{"pipe", nil, false},
		{"CLICOLOR_FORCE", map[string]string{"CLICOLOR_FORCE": "1"}, true},
		{"CLICOLOR_FORCE without TERM, as in CI", map[string]string{"CLICOLOR_FORCE": "true"}, true},
		{"CLICOLOR_FORCE=0", map[string]string{"CLICOLOR_FORCE": "0"}, false},
		{"NO_COLOR wins over CLICOLOR_FORCE", map[string]string{"CLICOLOR_FORCE": "1", "NO_COLOR": "1"}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			colorTestEnv(t, c.env)

			var out bytes.Buffer
			s := NewShell().(*DefaultShell)
			s.SetOutStream(&out)

			s.Warning("slow")
			s.Success("done")
			s.Info("plain ", s.Copyable("kool cloud deploy --use-build=7"))
			s.Println("printed as it is")

			expected := "slow\ndone\nplain kool cloud deploy --use-build=7\nprinted as it is\n"
			if c.color {
				expected = "\x1b[33mslow\x1b[0m\n\x1b[32mdone\x1b[0m\nplain \x1b[36mkool cloud deploy --use-build=7\x1b[0m\nprinted as it is\n"
			}

			if got := out.String(); got != expected {
				t.Errorf("expected %q, got %q", expected, got)
			}
		})
	}
}

func TestColorForcedLeavesJSONUntouched(t *testing.T) {
	colorTestEnv(t, map[string]string{"CLICOLOR_FORCE": "1", "KOOL_OUTPUT": "json"})

	var out, errOut bytes.Buffer
	s := NewShell()
	s.SetOutStream(&out)
	s.SetErrStream(&errOut)

	s.Println(`{"status":"ready"}`)
	s.Warning("slow")
	s.Error(errors.New("broken"))

	if got := out.String(); got != "{\"status\":\"ready\"}\n" {
		t.Errorf("stdout must carry the JSON as it is, got %q", got)
	}

	lines := strings.Split(strings.TrimSpace(errOut.String()), "\n")
	if len(lines) != 2 || lines[0] != "\x1b[33mslow\x1b[0m" || !strings.HasPrefix(lines[1], `{"error":"broken"`) {
		t.Errorf("expected a colored warning, then the JSON error object as it is, got %q", errOut.String())
	}
}
