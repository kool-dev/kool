package shell

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/builder"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/redact"
	"kool-dev/kool/core/ui"
	"os"
	"os/exec"
	"os/signal"
	"strings"

	"github.com/gookit/color"
)

type execCmdFnType func(string, ...string) *exec.Cmd
type execLookPathFnType func(string) (string, error)

var execCmdFn execCmdFnType = exec.Command
var execLookPathFn execLookPathFnType = exec.LookPath

// ErrLookPath error when we fail to find in PATH
var ErrLookPath = errors.New("command not found")

// RecursiveCall is used to proxy self-executaion commands internally
// instead of creating a whole new OS process
var RecursiveCall func([]string, io.Reader, io.Writer, io.Writer) error

// DefaultShell holds data for handling a shell
type DefaultShell struct {
	inStream       io.Reader
	outStream      io.Writer
	errStream      io.Writer
	outputTerminal io.Writer
	errorTerminal  io.Writer
	lookedUp       *lookupCache
	env            environment.EnvStorage
}

// OutputWritter implements basic output for CLIss
type OutputWritter interface {
	Println(...interface{})
	Printf(string, ...interface{})
	Warning(...interface{})
	Success(...interface{})
	Info(...interface{})
	// Copyable marks text the user copies, a command or a URL, for a
	// Warning, Success or Info line: cyan where those lines may be colored
	Copyable(string) string
}

// Outputable implements basic output handlers
type Outputable interface {
	OutStream() io.Writer
	SetOutStream(io.Writer)
	ErrStream() io.Writer
	SetErrStream(io.Writer)
}

type PathChecker interface {
	LookPath(builder.Command) error
}

// Shell implements functions for handling a shell
type Shell interface {
	OutputWritter
	Outputable
	PathChecker

	InStream() io.Reader
	SetInStream(io.Reader)

	Exec(builder.Command, ...string) (string, error)
	Interactive(builder.Command, ...string) error
	Error(error)

	IsTerminal() bool
	IsJSONOutput() bool
}

// NewShell creates a new shell
func NewShell() Shell {
	return &DefaultShell{
		inStream:       os.Stdin,
		outStream:      os.Stdout,
		errStream:      os.Stderr,
		outputTerminal: os.Stdout,
		errorTerminal:  os.Stderr,
		env:            environment.NewEnvStorage(),
		lookedUp:       newLookupCache(),
	}
}

// InStream get input stream
func (s *DefaultShell) InStream() io.Reader {
	return s.inStream
}

// IsTerminal tells whether this shell is attached
// to a full input/output terminal
func (s *DefaultShell) IsTerminal() bool {
	return NewTerminalChecker().IsTerminal(s.inStream, s.outStream)
}

// IsJSONOutput tells whether the shell is in JSON output mode
func (s *DefaultShell) IsJSONOutput() bool {
	return s.env.Get("KOOL_OUTPUT") == "json"
}

// SetInStream set input stream
func (s *DefaultShell) SetInStream(inStream io.Reader) {
	s.inStream = inStream
}

// OutStream get output stream
func (s *DefaultShell) OutStream() io.Writer {
	return s.outStream
}

// SetOutStream set output stream
func (s *DefaultShell) SetOutStream(outStream io.Writer) {
	if _, pipe := outStream.(*io.PipeWriter); !pipe {
		s.outputTerminal = outStream
	}
	s.outStream = outStream
}

// ErrStream get error stream
func (s *DefaultShell) ErrStream() io.Writer {
	return s.errStream
}

// SetErrStream set error stream
func (s *DefaultShell) SetErrStream(errStream io.Writer) {
	if _, pipe := errStream.(*io.PipeWriter); !pipe {
		s.errorTerminal = errStream
	}
	s.errStream = errStream
}

// Exec will execute the given command silently and return the combined
// error/standard output, and an error if any.
func (s *DefaultShell) Exec(command builder.Command, extraArgs ...string) (outStr string, err error) {
	var (
		cmd     *exec.Cmd
		out     []byte
		args    = command.Args()
		exe     = command.Cmd()
		verbose = s.env.IsTrue("KOOL_VERBOSE")
	)

	if len(extraArgs) > 0 {
		args = append(args, extraArgs...)
	}

	if verbose {
		_, _ = fmt.Fprintf(s.ErrStream(), "$ (exec) %s %s\n",
			exe,
			strings.Join(redact.Args(args), " "),
		)
	}

	cmd = execCmdFn(exe, args...)
	cmd.Env = os.Environ()
	cmd.Stdin = s.InStream()
	out, err = cmd.CombinedOutput()
	outStr = strings.TrimSpace(string(out))
	if err != nil && len(out) != 0 {
		// let's use the actual output for error, appending practical exec error
		// (most probably the later will be an non-zero exit status error),
		// wrapped so callers can still read its exit code
		err = fmt.Errorf("%s (%w)", outStr, err)
	}
	return
}

// Interactive runs the given command proxying current Stdin/Stdout/Stderr
// which makes it interactive for running even something like `bash`.
func (s *DefaultShell) Interactive(originalCmd builder.Command, extraArgs ...string) (err error) {
	var (
		cmdptr  *CommandWithPointers
		verbose = s.env.IsTrue("KOOL_VERBOSE")
		command = originalCmd.Copy()
	)

	command.AppendArgs(extraArgs...)

	// soon should refactor this into a struct with methods
	// so we can remove this too long list of returned values.
	if cmdptr, err = parseRedirects(command, s); err != nil {
		return
	}

	if verbose {
		checker := NewTerminalChecker()
		_, _ = fmt.Fprintf(s.ErrStream(), "$ (TTY in: %v out: %v) %s %s\n",
			checker.IsTerminal(cmdptr.in),
			checker.IsTerminal(cmdptr.out),
			cmdptr.Command.Cmd(),
			strings.Join(redact.Args(cmdptr.Args()), " "),
		)
	}

	if cmdptr.Command.Cmd() == "kool" && RecursiveCall != nil {
		if verbose {
			_, _ = fmt.Fprintln(s.ErrStream(), "[recursive call]")
		}
		err = RecursiveCall(cmdptr.Args(), cmdptr.in, cmdptr.out, cmdptr.err)
	} else {
		if err = s.LookPath(cmdptr.Command); err != nil {
			err = ErrLookPath
			return
		}

		err = s.execute(cmdptr.Cmd())

		defer cmdptr.Close()
	}
	return
}

// LookPath returns if the command exists
func (s *DefaultShell) LookPath(command builder.Command) (err error) {
	var (
		exe       = command.Cmd()
		hasLooked bool
	)

	if strings.HasPrefix(exe, "./") || strings.HasPrefix(exe, "/") || strings.HasPrefix(exe, "../") {
		// either absolute/relative path... don't need to check
		return
	}

	if hasLooked, err = s.lookedUp.fetch(exe); err != nil {
		return
	}

	if !hasLooked {
		_, err = execLookPathFn(exe)

		s.lookedUp.set(exe, err)
	}

	return
}

// Println execs Println on writer
func (s *DefaultShell) Println(out ...interface{}) {
	_, _ = fmt.Fprintln(s.OutStream(), out...)
}

// Printf execs Printf on writer
func (s *DefaultShell) Printf(format string, a ...interface{}) {
	_, _ = fmt.Fprintf(s.OutStream(), format, a...)
}

// diagnosticStream returns the stream for diagnostic messages.
// In JSON output mode, diagnostics go to stderr so stdout stays clean for data.
func (s *DefaultShell) diagnosticStream() io.Writer {
	if s.IsJSONOutput() {
		return s.errStream
	}
	return s.outStream
}

// useColor returns whether color output should be applied: on a terminal
// that is not TERM=dumb, or anywhere with CLICOLOR_FORCE; never with
// NO_COLOR set (ui.ColorEnabled)
func (s *DefaultShell) useColor() bool {
	stream := s.outputTerminal
	if stream == nil {
		stream = s.outStream
	}
	if s.IsJSONOutput() {
		stream = s.errorTerminal
		if stream == nil {
			stream = s.errStream
		}
	}
	return color.Enable && ui.ColorEnabled(stream)
}

// ReportedError marks an error whose structured diagnostic was already emitted.
type ReportedError struct{ Err error }

func (e ReportedError) Error() string { return e.Err.Error() }
func (e ReportedError) Unwrap() error { return e.Err }

// plainMessager is an error with a plain form for the JSON error object (an
// API error, whose Error() frames it for a terminal: status line, hint,
// error code), the rest being fields of their own
type plainMessager interface {
	error
	PlainMessage() string
}

// jsonErrorMessage is the "error" of the JSON error object: err's message,
// with an error in its tree that has a plain form replaced by that form, so
// a wrapping context ("deploy failed: …") is kept
func jsonErrorMessage(err error) string {
	msg := err.Error()

	var plain plainMessager
	if errors.As(err, &plain) {
		if framed := plain.Error(); framed != "" && strings.Contains(msg, framed) {
			msg = strings.Replace(msg, framed, plain.PlainMessage(), 1)
		}
	}

	return strings.TrimSpace(msg)
}

// useErrorColor tells whether an error, written to stderr, may be colored
// (ui.ColorEnabled)
func (s *DefaultShell) useErrorColor() bool {
	stream := s.errorTerminal
	if stream == nil {
		stream = s.errStream
	}
	return color.Enable && ui.ColorEnabled(stream)
}

// Error prints an error on stderr: in JSON output mode, as one JSON object
// (error, suggestions and the fields the error carries); otherwise in text,
// "✗ what failed", then its details (logs, docs, usage) and the hint last
// (errorText)
func (s *DefaultShell) Error(err error) {
	var reported ReportedError
	if errors.As(err, &reported) {
		return
	}
	if s.IsJSONOutput() {
		out := map[string]interface{}{"error": jsonErrorMessage(err), "suggestions": []string{}}
		for k, v := range errorFields(err) {
			if _, taken := out[k]; !taken {
				out[k] = v
			}
		}
		_ = json.NewEncoder(s.ErrStream()).Encode(out)
		return
	}
	_, _ = fmt.Fprint(s.ErrStream(), errorText(err, ui.DefaultSymbols(), ui.NewStyle(s.useErrorColor())))
}

// Warning warning message, in yellow where color is on
func (s *DefaultShell) Warning(out ...interface{}) {
	_, _ = fmt.Fprintln(s.diagnosticStream(), ui.NewStyle(s.useColor()).Yellow(fmt.Sprint(out...)))
}

// Success success message, in green where color is on
func (s *DefaultShell) Success(out ...interface{}) {
	_, _ = fmt.Fprintln(s.diagnosticStream(), ui.NewStyle(s.useColor()).Green(fmt.Sprint(out...)))
}

// Info info message: neutral progress, in the terminal's own color; a
// command or a URL in it is marked with Copyable
func (s *DefaultShell) Info(out ...interface{}) {
	_, _ = fmt.Fprintln(s.diagnosticStream(), fmt.Sprint(out...))
}

// Copyable marks text the user copies, a command or a URL: cyan where the
// lines of Warning, Success and Info may be colored
func (s *DefaultShell) Copyable(text string) string {
	return ui.NewStyle(s.useColor()).Cyan(text)
}

// Exec will execute the given command silently and return the combined
// error/standard output, and an error if any.
func Exec(exe string, args ...string) (outStr string, err error) {
	command := builder.NewCommand(exe, args...)
	s := NewShell()
	outStr, err = s.Exec(command)
	return
}

// Interactive runs the given command proxying current Stdin/Stdout/Stderr
// which makes it interactive for running even something like `bash`.
func Interactive(exe string, args ...string) (err error) {
	command := builder.NewCommand(exe, args...)
	s := NewShell()
	err = s.Interactive(command)
	return
}

// Println execs Println on writer
func Println(out ...interface{}) {
	NewShell().Println(out...)
}

// Printf execs Printf on writer
func Printf(format string, a ...interface{}) {
	NewShell().Printf(format, a...)
}

// Error error output
func Error(err error) {
	NewShell().Error(err)
}

// Warning warning message
func Warning(out ...interface{}) {
	NewShell().Warning(out...)
}

// Success success message
func Success(out ...interface{}) {
	NewShell().Success(out...)
}

func (s *DefaultShell) execute(cmd *exec.Cmd) (err error) {
	if err = cmd.Start(); err != nil {
		return
	}

	waitCh := make(chan error, 1)
	go func() {
		waitCh <- cmd.Wait()
		close(waitCh)
	}()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan)

	// You need a for loop to handle multiple signals
	for {
		select {
		case err = <-waitCh:
			signal.Reset()
			defer close(sigChan)
			return
		case sig := <-sigChan:
			if err := cmd.Process.Signal(sig); err != nil {
				// check if it is something we should care about
				if err.Error() != "os: process already finished" {
					s.Error(fmt.Errorf("error sending signal to child process %v %v", sig, err))
				}
			}
		}
	}
}
