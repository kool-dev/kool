package commands

import (
	"bufio"
	"fmt"
	"io"
	"kool-dev/kool/core/ui"
	"strings"
)

// KoolTask holds logic for running kool service as a long task
type KoolTask interface {
	KoolService
	Run([]string) error
}

// DefaultKoolTask holds data for running kool service as a long task
type DefaultKoolTask struct {
	KoolService
	message     string
	frameOutput bool
}

// NewKoolTask creates a new kool task
func NewKoolTask(message string, service KoolService) *DefaultKoolTask {
	return &DefaultKoolTask{
		KoolService: service,
		message:     message,
		frameOutput: true,
	}
}

// Run runs the service. In a terminal that allows animation (see
// ui.AnimationEnabled) a spinner on stderr says what is going on, the
// service's output prints above it, and one line tells how it ended. A
// KOOL_ACCESSIBLE user at a terminal gets a static line instead of the
// spinner, then the service's output and the same outcome line. Anywhere
// else (pipes, CI, agents, TERM=dumb, JSON output) the service writes
// straight to the streams, untouched.
func (t *DefaultKoolTask) Run(args []string) (err error) {
	sh := t.Shell()
	out, errOut := sh.OutStream(), sh.ErrStream()

	if sh.IsJSONOutput() {
		return t.Execute(args)
	}

	opts := ui.StepOptionsFor(out, out, errOut)

	if !opts.Animate {
		if !opts.Announce || !ui.IsTerminal(out) {
			return t.Execute(args)
		}

		step := ui.StartStep(opts, t.message)
		err = t.Execute(args)
		t.finish(step, err)
		return
	}

	step := ui.StartStep(opts, t.message)

	pipeReader, pipeWriter := io.Pipe()
	sh.SetOutStream(pipeWriter)
	sh.SetErrStream(pipeWriter)
	defer sh.SetOutStream(out)
	defer sh.SetErrStream(errOut)

	lines := make(chan string)

	readServiceOutput(pipeReader, lines)
	donePrinting := t.printServiceOutput(step, out, lines)

	err = <-t.execService(args)
	_ = pipeWriter.Close()
	<-donePrinting

	t.finish(step, err)

	return
}

// finish ends the step with the line telling how the service ended
func (t *DefaultKoolTask) finish(step *ui.Step, err error) {
	if err != nil {
		step.Fail(t.message)
	} else {
		step.Done(t.message)
	}
}

// SetFrameOutput sets whether the service's output lines are prefixed with ">"
func (t *DefaultKoolTask) SetFrameOutput(frame bool) {
	t.frameOutput = frame
}

func (t *DefaultKoolTask) execService(args []string) <-chan error {
	var err = make(chan error)

	go func() {
		defer close(err)
		err <- t.Execute(args)
	}()

	return err
}

func readServiceOutput(reader io.Reader, lines chan string) {
	bufReader := bufio.NewReader(reader)

	go func() {
		defer func() {
			close(lines)
		}()

		var (
			line string
			err  error
		)

		for err == nil {
			if line, err = bufReader.ReadString('\n'); strings.TrimSpace(line) != "" {
				lines <- strings.TrimSpace(line)
			}
		}
	}()
}

// printServiceOutput prints each line of the service's output to out, above
// the step's spinner, until lines closes
func (t *DefaultKoolTask) printServiceOutput(step *ui.Step, out io.Writer, lines <-chan string) <-chan struct{} {
	donePrinting := make(chan struct{})

	go func() {
		defer close(donePrinting)

		for line := range lines {
			if t.frameOutput {
				line = "> " + line
			}

			step.Above(func() {
				_, _ = fmt.Fprintln(out, line)
			})
		}
	}()

	return donePrinting
}
