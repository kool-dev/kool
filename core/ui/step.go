package ui

import (
	"fmt"
	"io"
	"time"
)

// StepOptions say where a Step writes and how
type StepOptions struct {
	// Out gets the permanent outcome line: stdout for text output, stderr
	// when stdout carries JSON
	Out io.Writer
	// Live gets the spinner, when Animate (stderr)
	Live io.Writer
	// Animate shows a spinner while the step runs
	Animate bool
	// Announce prints the step's text as a static line on Live (Out when
	// there is no Live) when it starts, for a terminal user who turned
	// animation off (KOOL_ACCESSIBLE)
	Announce bool
	// Style colors the outcome line's symbol
	Style Style
	// Symbols mark the outcome line
	Symbols Symbols
	// Now tells the time; time.Now when nil
	Now func() time.Time
}

// StepOptionsFor returns the options for a step whose outcome goes to out,
// for a process whose stdout and stderr are given: a spinner on stderr only
// when both are terminals (AnimationEnabled), a static start line instead
// for KOOL_ACCESSIBLE users at a terminal, and nothing but the outcome line
// otherwise (pipes, CI, agents)
func StepOptionsFor(out, stdout, stderr io.Writer) StepOptions {
	animate := AnimationEnabled(stdout, stderr)

	return StepOptions{
		Out:      out,
		Live:     stderr,
		Animate:  animate,
		Announce: !animate && Accessible() && IsTerminal(stderr),
		Style:    StyleFor(out),
		Symbols:  DefaultSymbols(),
	}
}

// Step shows one wait: a spinner while it runs (in a terminal), then a
// single permanent line telling how it ended, "✓ Deploy created (3.1s)"
type Step struct {
	opts    StepOptions
	spinner *Spinner
	started time.Time
	ended   bool
}

// StartStep starts showing a step saying text ("Creating deploy")
func StartStep(opts StepOptions, text string) *Step {
	if opts.Now == nil {
		opts.Now = time.Now
	}

	if len(opts.Symbols.Frames) == 0 {
		opts.Symbols = DefaultSymbols()
	}

	st := &Step{opts: opts, started: opts.Now()}

	switch {
	case opts.Animate && opts.Live != nil:
		st.spinner = NewSpinner(opts.Live, text+opts.Symbols.Ellipsis).ShowElapsed(true)
		st.spinner.frames = opts.Symbols.Frames
		st.spinner.now = opts.Now
		st.spinner.Start()
	case opts.Announce:
		announce := opts.Live
		if announce == nil {
			announce = opts.Out
		}
		_, _ = fmt.Fprintln(announce, text+opts.Symbols.Ellipsis)
	}

	return st
}

// Spinner returns the step's spinner; nil when it does not animate
func (st *Step) Spinner() *Spinner {
	return st.spinner
}

// SetText changes what the spinner says
func (st *Step) SetText(text string) {
	if st.spinner != nil {
		st.spinner.SetText(text + st.opts.Symbols.Ellipsis)
	}
}

// Above prints permanent lines above the spinner while the step runs;
// print must not call the step or its spinner (it runs holding the
// spinner's lock)
func (st *Step) Above(print func()) {
	if st.spinner != nil {
		st.spinner.Above(print)
		return
	}

	print()
}

// Elapsed is the time since the step started
func (st *Step) Elapsed() time.Duration {
	return st.opts.Now().Sub(st.started)
}

// Done ends the step with "✓ text", and how long it took when that was
// two seconds or more
func (st *Step) Done(text string) {
	st.end(st.opts.Style.Green(st.opts.Symbols.Success), text, true)
}

// Fail ends the step with "✗ text"
func (st *Step) Fail(text string) {
	st.end(st.opts.Style.Red(st.opts.Symbols.Failure), text, true)
}

// Stop ends the step without a line: the caller tells how it ended
func (st *Step) Stop() {
	st.end("", "", false)
}

func (st *Step) end(symbol, text string, print bool) {
	if st.ended {
		return
	}

	st.ended = true
	took := Took(st.Elapsed())

	if st.spinner != nil {
		st.spinner.Stop()
	}

	if !print {
		return
	}

	if took != "" {
		text += " (" + took + ")"
	}

	_, _ = fmt.Fprintln(st.opts.Out, symbol+" "+text)
}
