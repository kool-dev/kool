package shell

import (
	"bytes"
	"errors"
	"io"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/ui"
	"os"
	"os/exec"
	"reflect"
	"strings"
	"testing"
)

func readOutput(r io.Reader) (output string, err error) {
	var out []byte

	if out, err = io.ReadAll(r); err != nil {
		return
	}

	output = strings.TrimSpace(string(out))
	return
}

func newTestingOutputShell() (s Shell, buf *bytes.Buffer) {
	s = NewShell()
	buf = bytes.NewBufferString("")
	s.SetOutStream(buf)

	return
}

func TestNewShell(t *testing.T) {
	s := NewShell()

	if _, ok := s.(*DefaultShell); !ok {
		t.Error("NewShell() did not return a *DefaultShell")
	}

	if s.InStream() != os.Stdin {
		t.Error("NewShell() should initialize input stream with os.Stdin")
	}

	if s.OutStream() != os.Stdout {
		t.Error("NewShell() should initialize output stream with os.Stdout")
	}

	if s.ErrStream() != os.Stderr {
		t.Error("NewShell() should initialize error stream with os.Stderr")
	}
}

func TestSetInStreamDefaultShell(t *testing.T) {
	s := NewShell()

	r := bytes.NewReader([]byte{})
	s.SetInStream(r)

	if s.InStream() != r {
		t.Error("failed calling SetInStream() on *DefaultShell")
	}
}

func TestSetOutStreamDefaultShell(t *testing.T) {
	s := NewShell()

	w := bytes.NewBufferString("")
	s.SetOutStream(w)

	if s.OutStream() != w {
		t.Error("failed calling SetOutStream() on *DefaultShell")
	}
}

func TestSetErrStreamDefaultShell(t *testing.T) {
	s := NewShell()

	w := bytes.NewBufferString("")
	s.SetErrStream(w)

	if s.ErrStream() != w {
		t.Error("failed calling SetErrStream() on *DefaultShell")
	}
}

func TestExecDefaultShell(t *testing.T) {
	s := NewShell()
	command := builder.NewCommand("echo", "x")

	output, err := s.Exec(command)

	if err != nil {
		t.Errorf("unexpected error calling Exec on *DefaultShell, err: %v", err)
	}

	output = strings.TrimSpace(output)

	if output != "x" {
		t.Errorf("Exec failed; expected output 'x', got '%s'", output)
	}
}

func TestExecDockerComposeDefaultShell(t *testing.T) {
	s := &DefaultShell{
		inStream:  os.Stdin,
		outStream: io.Discard,
		errStream: os.Stderr,
		env:       environment.NewFakeEnvStorage(),
		lookedUp:  newLookupCache(),
	}

	s.env.Set("KOOL_NAME", "kool_test")

	command := &builder.FakeCommand{MockCmd: "command"}
	command.AppendArgs("ps")

	var (
		exeTest  string
		argsTest []string
	)

	originalExecCmdFn := execCmdFn
	execCmdFn = func(exe string, args ...string) *exec.Cmd {
		exeTest = exe
		argsTest = args
		return exec.Command("echo", "x1")
	}
	defer func() {
		execCmdFn = originalExecCmdFn
	}()

	_, _ = s.Exec(command, "extraArg")

	if exeTest != "command" {
		t.Errorf("expecting to run 'command', got '%s'", exeTest)
	}

	expectedArgs := []string{"ps", "extraArg"}
	if !reflect.DeepEqual(argsTest, expectedArgs) {
		t.Errorf("expecting args '%v', got '%v'", expectedArgs, argsTest)
	}
}

func TestExec(t *testing.T) {
	output, err := Exec("echo", "x")

	if err != nil {
		t.Errorf("unexpected error calling Exec on *DefaultShell, err: %v", err)
	}

	output = strings.TrimSpace(output)

	if output != "x" {
		t.Errorf("Exec failed; expected output 'x', got '%s'", output)
	}
}

func TestInteractiveDefaultShell(t *testing.T) {
	s := NewShell()

	var errFileNotFound = "no such file"

	if err := s.Interactive(builder.NewCommand("./test", "<", "x")); err == nil || !strings.Contains(err.Error(), errFileNotFound) {
		t.Errorf("should get error of file not found, but got: '%v'", err)
	}

	if err := s.Interactive(builder.NewCommand("something-does-no-exists")); err == nil || !strings.Contains(err.Error(), "command not found") {
		t.Errorf("should get error of command not found, but got: '%v'", err)
	}

	command := builder.NewCommand("echo", "x")

	r, w, _ := os.Pipe()
	s.SetOutStream(w)

	err := s.Interactive(command)

	_ = w.Close()

	if err != nil {
		t.Errorf("Interactive failed on *DefaultShell; expected no errors 'x', got '%v'", err)
	}

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)

	output := strings.TrimSpace(buf.String())

	if output != "x" {
		t.Errorf("Interactive failed on *DefaultShell; expected output 'x', got '%s'", output)
	}
}

func TestInteractiveDockerComposeDefaultShell(t *testing.T) {
	s := &DefaultShell{
		inStream:  os.Stdin,
		outStream: io.Discard,
		errStream: os.Stderr,
		env:       environment.NewFakeEnvStorage(),
		lookedUp:  newLookupCache(),
	}

	s.env.Set("KOOL_NAME", "kool_test")

	command := &builder.FakeCommand{MockCmd: "command"}
	command.AppendArgs("ps")

	var (
		exeTest  string
		argsTest []string
	)

	originalExecCmdFn := execCmdFn
	execCmdFn = func(exe string, args ...string) *exec.Cmd {
		exeTest = exe
		argsTest = args
		return exec.Command("echo", "x1")
	}

	originalExecLookPath := execLookPathFn
	execLookPathFn = func(exe string) (string, error) {
		return "", nil
	}
	defer func() {
		execCmdFn = originalExecCmdFn
		execLookPathFn = originalExecLookPath
	}()

	err := s.Interactive(command, "extraArg")

	if err != nil {
		t.Errorf("Interactive failed on *DefaultShell; expected no errors 'x', got '%v'", err)
	}

	if exeTest != "command" {
		t.Errorf("expecting to run 'command', got '%s'", exeTest)
	}

	expectedArgs := []string{"ps", "extraArg"}
	if !reflect.DeepEqual(argsTest, expectedArgs) {
		t.Errorf("expecting args '%v', got '%v'", expectedArgs, argsTest)
	}
}

func TestInteractive(t *testing.T) {
	r, w, _ := os.Pipe()

	originalStdout := os.Stdout
	os.Stdout = w
	defer func() {
		os.Stdout = originalStdout
	}()

	err := Interactive("echo", "x")

	_ = w.Close()

	if err != nil {
		t.Errorf("Interactive failed on *DefaultShell; expected no errors 'x', got '%v'", err)
	}

	var buf bytes.Buffer
	_, _ = io.Copy(&buf, r)

	output := strings.TrimSpace(buf.String())

	if output != "x" {
		t.Errorf("Interactive failed on *DefaultShell; expected output 'x', got '%s'", output)
	}
}

func TestInteractiveLookPathErrorDefaultShell(t *testing.T) {
	s := NewShell()

	if err := s.LookPath(builder.NewCommand("./relative")); err != nil {
		t.Errorf("unexpected lookPath error on relative: %v", err)
	}
	if err := s.LookPath(builder.NewCommand("../relative2")); err != nil {
		t.Errorf("unexpected lookPath error on relative2: %v", err)
	}
	if err := s.LookPath(builder.NewCommand("/absolute")); err != nil {
		t.Errorf("unexpected lookPath error on absolute: %v", err)
	}

	originalExecLookPath := execLookPathFn
	execLookPathFn = func(exe string) (string, error) {
		return "", errors.New("error")
	}
	defer func() {
		execLookPathFn = originalExecLookPath
	}()

	command := builder.NewCommand("echo", "x")

	err := s.Interactive(command)

	if err == nil {
		t.Errorf("expecting error '%v', got none", ErrLookPath)
	} else if !errors.Is(err, ErrLookPath) {
		t.Errorf("expecting error '%v', got '%v'", ErrLookPath, err)
	}
}

func TestPrintlnShell(t *testing.T) {
	o, b := newTestingOutputShell()

	expected := "testing text"
	o.Println(expected)

	output, err := readOutput(b)

	if err != nil {
		t.Fatal(err)
	}

	if output != expected {
		t.Errorf("expecting output '%s', got '%s'", expected, output)
	}
}

func TestPrintfShell(t *testing.T) {
	o, b := newTestingOutputShell()

	expected := "testing text"
	o.Printf("testing %s", "text")

	output, err := readOutput(b)

	if err != nil {
		t.Fatal(err)
	}

	if output != expected {
		t.Errorf("expecting output '%s', got '%s'", expected, output)
	}
}

func TestErrorShell(t *testing.T) {
	o, b := newTestingOutputShell()
	errOut := bytes.NewBufferString("")
	o.SetErrStream(errOut)

	o.Error(errors.New("testing error"))

	if b.Len() != 0 {
		t.Errorf("an error goes to stderr, got %q on stdout", b.String())
	}

	output, err := readOutput(errOut)

	if err != nil {
		t.Fatal(err)
	}

	expected := ui.DefaultSymbols().Failure + " testing error"

	if output != expected {
		t.Errorf("expecting output '%s', got '%s'", expected, output)
	}
}

func TestWarningShell(t *testing.T) {
	o, b := newTestingOutputShell()

	o.Warning("testing warning")

	output, err := readOutput(b)

	if err != nil {
		t.Fatal(err)
	}

	expected := "testing warning"

	if output != expected {
		t.Errorf("expecting output '%s', got '%s'", expected, output)
	}
}

func TestSuccessShell(t *testing.T) {
	o, b := newTestingOutputShell()

	o.Success("testing success")

	output, err := readOutput(b)

	if err != nil {
		t.Fatal(err)
	}

	expected := "testing success"

	if output != expected {
		t.Errorf("expecting output '%s', got '%s'", expected, output)
	}
}

func TestIsJSONOutput(t *testing.T) {
	s := NewShell()
	s.(*DefaultShell).env = environment.NewFakeEnvStorage()

	if s.IsJSONOutput() {
		t.Error("expected IsJSONOutput to be false by default")
	}

	s.(*DefaultShell).env.Set("KOOL_OUTPUT", "json")
	if !s.IsJSONOutput() {
		t.Error("expected IsJSONOutput to be true when KOOL_OUTPUT=json")
	}
}

func TestDiagnosticsRoutedToStderrInJSONMode(t *testing.T) {
	s := NewShell()
	s.(*DefaultShell).env = environment.NewFakeEnvStorage()
	s.(*DefaultShell).env.Set("KOOL_OUTPUT", "json")

	outBuf := bytes.NewBufferString("")
	errBuf := bytes.NewBufferString("")
	s.SetOutStream(outBuf)
	s.SetErrStream(errBuf)

	s.Warning("test warning")

	if outBuf.Len() > 0 {
		t.Errorf("stdout should be empty in JSON mode, got: %s", outBuf.String())
	}

	if errBuf.Len() == 0 {
		t.Error("stderr should have diagnostic output in JSON mode")
	}
}

func TestColorDisabledOnNonTTY(t *testing.T) {
	s := NewShell()
	s.(*DefaultShell).env = environment.NewFakeEnvStorage()

	outBuf := bytes.NewBufferString("")
	s.SetOutStream(outBuf)
	s.SetErrStream(outBuf)

	s.Error(errors.New("test"))

	output := outBuf.String()
	if strings.Contains(output, "\x1b[") {
		t.Errorf("expected no ANSI codes on non-TTY output, got: %s", output)
	}
}

func TestRecursiveInteractiveCommand(t *testing.T) {
	s := NewShell()
	command := builder.NewCommand("kool", "-v")

	var (
		calledRecursive     = false
		calledRecursiveArgs []string
	)

	oldRecursiveCall := RecursiveCall
	defer func() {
		RecursiveCall = oldRecursiveCall
	}()

	// set published RecursiveCall handler
	RecursiveCall = func(args []string, in io.Reader, out, err io.Writer) error {
		calledRecursive = true
		calledRecursiveArgs = args
		return nil
	}

	err := s.Interactive(command)

	if err != nil {
		t.Errorf("unexpected error calling recursive kool: %s", err.Error())
	}

	if !calledRecursive || len(calledRecursiveArgs) != 1 || calledRecursiveArgs[0] != "-v" {
		t.Errorf("unexpected recursive call - args: %v", calledRecursiveArgs)
	}
}

func TestVerbose(t *testing.T) {
	s := NewShell()

	s.(*DefaultShell).env = environment.NewFakeEnvStorage()
	s.(*DefaultShell).env.Set("KOOL_VERBOSE", "true")

	cmd := &builder.FakeCommand{MockCmd: "some-command"}

	buff := bytes.NewBuffer([]byte(""))
	s.SetErrStream(buff)

	_ = s.Interactive(cmd, "arg1")

	verboseOutput := buff.String()
	if !strings.Contains(verboseOutput, "TTY in") || !strings.Contains(verboseOutput, "some-command") || !strings.Contains(verboseOutput, "arg1") {
		t.Errorf("unexpected StdErr verbose output: %v", verboseOutput)
	}
}
func TestVerboseRecursive(t *testing.T) {
	s := NewShell()

	s.(*DefaultShell).env = environment.NewFakeEnvStorage()
	s.(*DefaultShell).env.Set("KOOL_VERBOSE", "true")

	cmd := &builder.FakeCommand{MockCmd: "kool", ArgsAppend: []string{"something"}}

	buff := bytes.NewBuffer([]byte(""))
	s.SetErrStream(buff)

	RecursiveCall = func(s []string, r io.Reader, w1, w2 io.Writer) error {
		if len(s) != 1 || s[0] != "something" {
			t.Errorf("bad recursive call parameters: %v", s)
		}
		return nil
	}

	_ = s.Interactive(cmd)

	verboseOutput := buff.String()
	if !strings.Contains(verboseOutput, "[recursive call]") {
		t.Errorf("unexpected StdErr verbose output: %v", verboseOutput)
	}
}

func TestVerboseRedactsCredentials(t *testing.T) {
	s := NewShell()

	s.(*DefaultShell).env = environment.NewFakeEnvStorage()
	s.(*DefaultShell).env.Set("KOOL_VERBOSE", "true")

	buff := bytes.NewBuffer([]byte(""))
	s.SetErrStream(buff)

	if _, err := s.Exec(builder.NewCommand("echo", "login", "-u", "AWS", "--password-stdin", "registry.example.com")); err != nil {
		t.Fatalf("unexpected error from Exec: %v", err)
	}

	kubectl := &builder.FakeCommand{MockCmd: "kool-fake-kubectl", ArgsAppend: []string{"--server", "https://k8s.example.com", "--token", "k8s-secret-token", "exec", "pod/app"}}
	_ = s.Interactive(kubectl, "--build-arg", "NPM_TOKEN=npm-secret")

	verboseOutput := buff.String()

	for _, secret := range []string{"AWS", "k8s-secret-token", "npm-secret"} {
		if strings.Contains(verboseOutput, secret) {
			t.Errorf("verbose output printed a credential (%q): %s", secret, verboseOutput)
		}
	}

	for _, expected := range []string{
		"$ (exec) echo login -u [REDACTED] --password-stdin registry.example.com",
		"kool-fake-kubectl --server https://k8s.example.com --token [REDACTED] exec pod/app --build-arg NPM_TOKEN=[REDACTED]",
	} {
		if !strings.Contains(verboseOutput, expected) {
			t.Errorf("expected verbose output to contain %q; got %s", expected, verboseOutput)
		}
	}
}
