package commands

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/core/ui"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/creack/pty"
)

type koolTaskServiceTest struct {
	DefaultKoolService
	CalledExecute bool
	MockError     error
	MockOutput    string
}

func (t *koolTaskServiceTest) Execute(args []string) error {
	t.CalledExecute = true

	if t.MockOutput != "" {
		t.Shell().Println(t.MockOutput)
	}

	return t.MockError
}

func newKoolServiceTest() *DefaultKoolService {
	service := &DefaultKoolService{
		shell.NewShell(),
	}
	buf := bytes.NewBufferString("")
	service.Shell().SetOutStream(buf)
	return service
}

func newKoolTaskServiceTest() *koolTaskServiceTest {
	return &koolTaskServiceTest{
		*newKoolServiceTest(),
		false,
		nil,
		"",
	}
}

// newKoolTaskTestService returns a service printing output, writing to
// stdout and stderr; a terminal among them is its stdin too, as when run
// from a shell prompt (the wrapper this replaced only drew, and broke, with
// stdin a terminal)
func newKoolTaskTestService(output string, stdout, stderr io.Writer) *koolTaskServiceTest {
	service := newKoolTaskServiceTest()
	service.MockOutput = output
	service.Shell().SetOutStream(stdout)
	service.Shell().SetErrStream(stderr)
	for _, stream := range []io.Writer{stdout, stderr} {
		if file, ok := stream.(*os.File); ok {
			service.Shell().SetInStream(file)
		}
	}
	return service
}

// taskTerminal is a pseudo-terminal whose output a test reads back
type taskTerminal struct {
	tty  *os.File
	mu   sync.Mutex
	buf  bytes.Buffer
	done chan struct{}
}

// openTaskTerminal opens a pseudo-terminal cols columns wide (0: a terminal
// that reports no width, as some CI pseudo-terminals and `docker exec -t` do)
func openTaskTerminal(t *testing.T, cols uint16) *taskTerminal {
	t.Helper()

	master, tty, err := pty.Open()
	if err != nil {
		t.Fatalf("failed creating PTY for testing: %v", err)
	}

	if err = pty.Setsize(tty, &pty.Winsize{Rows: 24, Cols: cols}); err != nil {
		t.Fatalf("failed sizing PTY: %v", err)
	}

	term := &taskTerminal{tty: tty, done: make(chan struct{})}

	go func() {
		defer close(term.done)

		chunk := make([]byte, 1024)
		for {
			n, err := master.Read(chunk)
			term.mu.Lock()
			term.buf.Write(chunk[:n])
			term.mu.Unlock()

			if err != nil {
				return
			}
		}
	}()

	t.Cleanup(func() {
		// closing the terminal side ends the reader with EIO
		_ = tty.Close()
		<-term.done
		_ = master.Close()
	})

	return term
}

// output waits until the terminal shows want (5s at most) and returns all
// it showed, with the "\r\n" the terminal makes of "\n" back to "\n"
func (term *taskTerminal) output(want string) string {
	deadline := time.Now().Add(5 * time.Second)

	for {
		term.mu.Lock()
		got := strings.ReplaceAll(term.buf.String(), "\r\n", "\n")
		term.mu.Unlock()

		if strings.Contains(got, want) || time.Now().After(deadline) {
			return got
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// unsetTaskEnv unsets key for the test, restoring it afterwards
func unsetTaskEnv(t *testing.T, key string) {
	t.Helper()

	t.Setenv(key, "") // restores the original value on cleanup
	_ = os.Unsetenv(key)
}

// animatedTaskEnv sets an environment where a terminal animates and colors
func animatedTaskEnv(t *testing.T) {
	t.Helper()

	t.Setenv("TERM", "xterm-256color")
	t.Setenv("KOOL_OUTPUT", "text")
	unsetTaskEnv(t, ui.AccessibleEnv)
	unsetTaskEnv(t, "NO_COLOR")
}

func TestNewKoolTask(t *testing.T) {
	service := newKoolTaskServiceTest()
	task := NewKoolTask("testing", service)

	if task.message != "testing" {
		t.Errorf("expecting message 'testing' on KoolTask, got '%s'", task.message)
	}

	if !task.frameOutput {
		t.Error("expecting KoolTask to frame output by default")
	}

	task.SetFrameOutput(false)

	if task.frameOutput {
		t.Error("expecting SetFrameOutput(false) to turn off framing")
	}
}

func TestKoolTaskWithoutTerminalLeavesOutputUntouched(t *testing.T) {
	animatedTaskEnv(t)

	for _, failing := range []bool{false, true} {
		t.Run(fmt.Sprintf("failing=%v", failing), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			service := newKoolTaskTestService("testing output", &stdout, &stderr)
			if failing {
				service.MockError = errors.New("error execute")
			}

			err := NewKoolTask("testing", service).Run([]string{})

			if !service.CalledExecute {
				t.Error("did not call Execute on task KoolService")
			}

			if failing && (err == nil || err.Error() != "error execute") {
				t.Errorf("expecting the service error, got %v", err)
			} else if !failing && err != nil {
				t.Errorf("unexpected error: %v", err)
			}

			if stdout.String() != "testing output\n" {
				t.Errorf("expecting the service output alone on stdout, got %q", stdout.String())
			}

			if stderr.Len() != 0 {
				t.Errorf("expecting nothing on stderr, got %q", stderr.String())
			}
		})
	}
}

func TestKoolTaskOnTerminalAnyWidth(t *testing.T) {
	animatedTaskEnv(t)

	for _, cols := range []uint16{0, 1, 2, 10, 80} {
		for _, frame := range []bool{true, false} {
			t.Run(fmt.Sprintf("cols=%d/frame=%v", cols, frame), func(t *testing.T) {
				term := openTaskTerminal(t, cols)
				service := newKoolTaskTestService("service line", term.tty, term.tty)
				task := NewKoolTask("testing", service)
				task.SetFrameOutput(frame)

				if err := task.Run([]string{}); err != nil {
					t.Fatalf("unexpected error: %v", err)
				}

				symbols := ui.DefaultSymbols()
				outcome := ui.NewStyle(true).Green(symbols.Success) + " testing\n"
				output := term.output(outcome)

				// printed above the spinner: its line is cleared first
				line := "\r\x1b[Kservice line\n"
				if frame {
					line = "\r\x1b[K> service line\n"
				}

				if !strings.Contains(output, line) {
					t.Errorf("expecting the service output line %q, got %q", line, output)
				}

				if !strings.HasSuffix(output, outcome) {
					t.Errorf("expecting the outcome line %q last, got %q", outcome, output)
				}

				if !strings.Contains(output, "\r\x1b[K") {
					t.Errorf("expecting the spinner to draw on a terminal, got %q", output)
				}
			})
		}
	}
}

func TestKoolTaskFailingOnTerminal(t *testing.T) {
	animatedTaskEnv(t)

	term := openTaskTerminal(t, 0)
	service := newKoolTaskTestService("", term.tty, term.tty)
	service.MockError = errors.New("error execute")

	err := NewKoolTask("testing", service).Run([]string{})

	if err == nil || err.Error() != "error execute" {
		t.Errorf("expecting the service error, got %v", err)
	}

	outcome := ui.NewStyle(true).Red(ui.DefaultSymbols().Failure) + " testing\n"
	if output := term.output(outcome); !strings.HasSuffix(output, outcome) {
		t.Errorf("expecting the failure line %q, got %q", outcome, output)
	}
}

func TestKoolTaskNoColor(t *testing.T) {
	animatedTaskEnv(t)
	t.Setenv("NO_COLOR", "1")

	term := openTaskTerminal(t, 80)
	service := newKoolTaskTestService("service line", term.tty, term.tty)

	if err := NewKoolTask("testing", service).Run([]string{}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	outcome := ui.DefaultSymbols().Success + " testing\n"
	output := term.output(outcome)

	if !strings.HasSuffix(output, outcome) {
		t.Errorf("expecting the outcome line %q, got %q", outcome, output)
	}

	if strings.Contains(output, "\x1b[0m") || strings.Contains(output, "\x1b[3") {
		t.Errorf("expecting no color under NO_COLOR, got %q", output)
	}
}

func TestKoolTaskDoesNotAnimate(t *testing.T) {
	cases := []struct {
		name           string
		env            map[string]string
		ttyOut, ttyErr bool
	}{
		{"TERM=dumb", map[string]string{"TERM": "dumb"}, true, true},
		{"KOOL_ACCESSIBLE, stdout not a terminal", map[string]string{ui.AccessibleEnv: "1"}, false, true},
		{"KOOL_ACCESSIBLE, stderr not a terminal", map[string]string{ui.AccessibleEnv: "1"}, true, false},
		{"JSON output", map[string]string{"KOOL_OUTPUT": "json"}, true, true},
		{"stdout not a terminal", nil, false, true},
		{"stderr not a terminal", nil, true, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			animatedTaskEnv(t)
			for key, value := range c.env {
				t.Setenv(key, value)
			}

			term := openTaskTerminal(t, 0)

			var stdoutBuf, stderrBuf bytes.Buffer
			var stdout, stderr io.Writer = &stdoutBuf, &stderrBuf
			if c.ttyOut {
				stdout = term.tty
			}
			if c.ttyErr {
				stderr = term.tty
			}

			service := newKoolTaskTestService("service line", stdout, stderr)

			if err := NewKoolTask("testing", service).Run([]string{}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			want := "service line\n"
			if !c.ttyOut {
				want = ""
			}
			output := term.output(want) + stdoutBuf.String() + stderrBuf.String()

			if output != "service line\n" {
				t.Errorf("expecting the service output alone, got %q", output)
			}
		})
	}
}

func TestKoolTaskAccessibleAnnouncesWithoutAnimation(t *testing.T) {
	for _, noColor := range []bool{false, true} {
		t.Run(fmt.Sprintf("NO_COLOR=%v", noColor), func(t *testing.T) {
			animatedTaskEnv(t)
			t.Setenv(ui.AccessibleEnv, "1")
			if noColor {
				t.Setenv("NO_COLOR", "1")
			}

			term := openTaskTerminal(t, 0)
			service := newKoolTaskTestService("service line", term.tty, term.tty)

			if err := NewKoolTask("testing", service).Run([]string{}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			symbols := ui.DefaultSymbols()
			if symbols.Success != "+" {
				t.Fatalf("expecting ASCII symbols under %s, got %q", ui.AccessibleEnv, symbols.Success)
			}

			want := "testing...\nservice line\n" + ui.NewStyle(!noColor).Green(symbols.Success) + " testing\n"
			if output := term.output(want); output != want {
				t.Errorf("expecting a static line, the output and the outcome:\n got %q\nwant %q", output, want)
			}
		})
	}
}
