package ui

import (
	"bytes"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"
)

// fakeTerminals makes the given streams terminals, and sets the
// environment to env, for the duration of the test
func fakeTerminals(t *testing.T, env map[string]string, terminals ...any) {
	t.Helper()

	origTerminal, origLookup, origGoos := isTerminal, lookupEnv, goos
	t.Cleanup(func() { isTerminal, lookupEnv, goos = origTerminal, origLookup, origGoos })

	isTerminal = func(stream any) bool {
		for _, terminal := range terminals {
			if stream == terminal {
				return true
			}
		}
		return false
	}

	lookupEnv = func(key string) (string, bool) {
		value, ok := env[key]
		return value, ok
	}
}

func TestColorEnabled(t *testing.T) {
	tty, pipe := &bytes.Buffer{}, &bytes.Buffer{}

	cases := []struct {
		name   string
		env    map[string]string
		stream any
		want   bool
	}{
		{"terminal", map[string]string{"TERM": "xterm-256color"}, tty, true},
		{"pipe", map[string]string{"TERM": "xterm-256color"}, pipe, false},
		{"NO_COLOR set", map[string]string{"NO_COLOR": "1"}, tty, false},
		{"NO_COLOR empty still counts, as kool always read it", map[string]string{"NO_COLOR": ""}, tty, false},
		{"TERM=dumb", map[string]string{"TERM": "dumb"}, tty, false},
		{"nil stream", nil, nil, false},
		{"CLICOLOR_FORCE colors a pipe", map[string]string{ColorForceEnv: "1"}, pipe, true},
		{"CLICOLOR_FORCE colors without a stream", map[string]string{ColorForceEnv: "yes"}, nil, true},
		{"CLICOLOR_FORCE wins over TERM=dumb", map[string]string{ColorForceEnv: "1", "TERM": "dumb"}, pipe, true},
		{"CLICOLOR_FORCE=0 forces nothing", map[string]string{ColorForceEnv: "0"}, pipe, false},
		{"CLICOLOR_FORCE empty forces nothing", map[string]string{ColorForceEnv: ""}, pipe, false},
		{"NO_COLOR wins over CLICOLOR_FORCE", map[string]string{ColorForceEnv: "1", "NO_COLOR": "1"}, tty, false},
		{"empty NO_COLOR wins over CLICOLOR_FORCE too", map[string]string{ColorForceEnv: "1", "NO_COLOR": ""}, pipe, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeTerminals(t, c.env, tty)

			if got := ColorEnabled(c.stream); got != c.want {
				t.Fatalf("ColorEnabled = %v, want %v", got, c.want)
			}
		})
	}
}

func TestAnimationEnabled(t *testing.T) {
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}

	cases := []struct {
		name      string
		env       map[string]string
		terminals []any
		want      bool
	}{
		{"both terminals", nil, []any{stdout, stderr}, true},
		{"stdout piped", nil, []any{stderr}, false},
		{"stderr piped", nil, []any{stdout}, false},
		{"neither (CI, agents)", nil, nil, false},
		{"TERM=dumb", map[string]string{"TERM": "dumb"}, []any{stdout, stderr}, false},
		{"KOOL_ACCESSIBLE", map[string]string{AccessibleEnv: "1"}, []any{stdout, stderr}, false},
		{"KOOL_ACCESSIBLE=0 is off", map[string]string{AccessibleEnv: "0"}, []any{stdout, stderr}, true},
		{"NO_COLOR does not stop animation", map[string]string{"NO_COLOR": "1"}, []any{stdout, stderr}, true},
		{"CLICOLOR_FORCE does not animate a pipe", map[string]string{ColorForceEnv: "1"}, []any{stderr}, false},
		{"CLICOLOR_FORCE does not animate without terminals", map[string]string{ColorForceEnv: "1"}, nil, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeTerminals(t, c.env, c.terminals...)

			if got := AnimationEnabled(stdout, stderr); got != c.want {
				t.Fatalf("AnimationEnabled = %v, want %v", got, c.want)
			}
		})
	}
}

func TestUnicodeEnabled(t *testing.T) {
	cases := []struct {
		name string
		goos string
		env  map[string]string
		want bool
	}{
		{"linux", "linux", nil, true},
		{"darwin", "darwin", nil, true},
		{"legacy windows console", "windows", nil, false},
		{"windows terminal", "windows", map[string]string{"WT_SESSION": "abc"}, true},
		{"vs code on windows", "windows", map[string]string{"TERM_PROGRAM": "vscode"}, true},
		{"TERM=dumb", "linux", map[string]string{"TERM": "dumb"}, false},
		{"KOOL_ACCESSIBLE", "linux", map[string]string{AccessibleEnv: "true"}, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeTerminals(t, c.env)
			goos = c.goos

			if got := UnicodeEnabled(); got != c.want {
				t.Fatalf("UnicodeEnabled = %v, want %v", got, c.want)
			}

			symbols := DefaultSymbols()
			if c.want != (symbols.Success == "✓") {
				t.Fatalf("unexpected symbols for unicode=%v: %+v", c.want, symbols)
			}
		})
	}
}

func TestStyleOnlyColorsWhenEnabled(t *testing.T) {
	if got := NewStyle(false).Green("ok"); got != "ok" {
		t.Fatalf("plain style added codes: %q", got)
	}

	if got := NewStyle(true).Green("ok"); got != "\x1b[32mok\x1b[0m" {
		t.Fatalf("unexpected colored text: %q", got)
	}

	if got := NewStyle(true).Bold(""); got != "" {
		t.Fatalf("empty text got codes: %q", got)
	}
}

func TestClockAndTook(t *testing.T) {
	clocks := map[time.Duration]string{
		0:                    "0:00",
		52 * time.Second:     "0:52",
		12*time.Minute + 5e9: "12:05",
		time.Hour + 2*time.Minute + 3*time.Second: "1:02:03",
		-time.Second: "0:00",
	}
	for d, want := range clocks {
		if got := Clock(d); got != want {
			t.Errorf("Clock(%s) = %q, want %q", d, got, want)
		}
	}

	tooks := map[time.Duration]string{
		1900 * time.Millisecond:   "",
		3100 * time.Millisecond:   "3.1s",
		45 * time.Second:          "45s",
		65 * time.Second:          "1m05s",
		time.Hour + 2*time.Minute: "1h02m",
	}
	for d, want := range tooks {
		if got := Took(d); got != want {
			t.Errorf("Took(%s) = %q, want %q", d, got, want)
		}
	}
}

// syncBuffer is a bytes.Buffer safe for the spinner's goroutine
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newTestSpinner(out *syncBuffer, width int) *Spinner {
	s := NewSpinner(out, "Creating deploy...")
	s.frames = []string{"|", "/"}
	s.width = func() int { return width }
	s.interval = time.Hour // frames only when the test draws them
	return s
}

func TestSpinnerDrawsClearsAndStops(t *testing.T) {
	out := &syncBuffer{}
	s := newTestSpinner(out, 80)

	if out.String() != "" {
		t.Fatal("a spinner wrote before Start")
	}

	s.Start()
	if !s.Active() {
		t.Fatal("spinner not active after Start")
	}

	s.SetText("Waiting   for\nthe deploy")
	s.Above(func() { _, _ = out.Write([]byte("permanent line\n")) })
	s.Stop()
	s.Stop() // a second Stop does nothing

	want := clearLine + "| Creating deploy..." +
		clearLine + "| Waiting for the deploy" +
		clearLine + "permanent line\n" +
		clearLine + "| Waiting for the deploy" +
		clearLine

	if got := out.String(); got != want {
		t.Fatalf("unexpected spinner output:\n got %q\nwant %q", got, want)
	}
}

func TestSpinnerLineNeverWraps(t *testing.T) {
	out := &syncBuffer{}
	s := newTestSpinner(out, 20)

	s.Start()
	s.SetText("rolling out · app 1/2 ready · worker 0/1 · 0:52")
	s.Stop()

	for _, frame := range strings.Split(out.String(), clearLine) {
		if width := len([]rune(frame)); width > 19 {
			t.Fatalf("frame wider than the terminal less one column (%d): %q", width, frame)
		}
	}
}

func TestSpinnerLineFitsTinyTerminals(t *testing.T) {
	for width := 0; width <= 6; width++ {
		out := &syncBuffer{}
		s := newTestSpinner(out, width)

		s.Start()
		s.Stop()

		limit := max(width-1, 1)
		for _, frame := range strings.Split(out.String(), clearLine) {
			if got := runewidth.StringWidth(frame); got > limit {
				t.Errorf("width %d: frame %q is %d columns, more than %d", width, frame, got, limit)
			}
		}
	}
}

func TestSpinnerShowsElapsedFromASecond(t *testing.T) {
	out := &syncBuffer{}
	s := newTestSpinner(out, 80).ShowElapsed(true)

	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	s.now = func() time.Time { return now }

	s.Start()
	now = now.Add(500 * time.Millisecond)
	s.SetText("a")
	now = now.Add(62 * time.Second)
	s.SetText("b")
	s.Stop()

	got := out.String()
	if !strings.Contains(got, "| a"+clearLine) || !strings.Contains(got, "| b 1:02") {
		t.Fatalf("unexpected elapsed rendering: %q", got)
	}
}

func TestStepWithoutTerminalPrintsOnlyTheOutcome(t *testing.T) {
	out := &bytes.Buffer{}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)

	st := StartStep(StepOptions{Out: out, Symbols: SymbolsFor(true), Now: func() time.Time { return now }}, "Creating deploy")
	if out.Len() != 0 {
		t.Fatalf("a step without a terminal announced itself: %q", out.String())
	}

	now = now.Add(3100 * time.Millisecond)
	st.Done("Deploy created")
	st.Fail("ignored: the step already ended")

	if got := out.String(); got != "✓ Deploy created (3.1s)\n" {
		t.Fatalf("unexpected outcome line: %q", got)
	}
}

func TestStepAnnouncesForAccessibleTerminals(t *testing.T) {
	out := &bytes.Buffer{}

	st := StartStep(StepOptions{Out: out, Announce: true, Symbols: SymbolsFor(false)}, "Creating deploy")
	st.Fail("could not create the deploy")

	if got := out.String(); got != "Creating deploy...\nx could not create the deploy\n" {
		t.Fatalf("unexpected accessible output: %q", got)
	}
}

func TestStepColorsOnlyTheSymbol(t *testing.T) {
	out := &bytes.Buffer{}

	StartStep(StepOptions{Out: out, Style: NewStyle(true), Symbols: SymbolsFor(true)}, "x").Done("Deploy started")

	if got := out.String(); got != "\x1b[32m✓\x1b[0m Deploy started\n" {
		t.Fatalf("unexpected colored outcome: %q", got)
	}
}

func TestStepAnimatesOnLiveStreamOnly(t *testing.T) {
	out, live := &bytes.Buffer{}, &syncBuffer{}

	st := StartStep(StepOptions{Out: out, Live: live, Animate: true, Symbols: SymbolsFor(true)}, "Creating deploy")
	st.Above(func() { _, _ = out.Write([]byte("line\n")) })
	st.Done("Deploy created")

	if strings.Contains(out.String(), "\r") || strings.Contains(out.String(), "\x1b") {
		t.Fatalf("redraws leaked into the outcome stream: %q", out.String())
	}

	if out.String() != "line\n✓ Deploy created\n" {
		t.Fatalf("unexpected outcome stream: %q", out.String())
	}

	if !strings.Contains(live.String(), "Creating deploy…") || !strings.HasSuffix(live.String(), clearLine) {
		t.Fatalf("spinner did not draw then clear its line: %q", live.String())
	}
}

func TestStepOptionsFor(t *testing.T) {
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}

	fakeTerminals(t, nil, stdout, stderr)
	if opts := StepOptionsFor(stdout, stdout, stderr); !opts.Animate || opts.Announce || opts.Live != stderr || !opts.Style.Enabled() {
		t.Fatalf("unexpected terminal options: %+v", opts)
	}

	fakeTerminals(t, map[string]string{AccessibleEnv: "1"}, stdout, stderr)
	if opts := StepOptionsFor(stdout, stdout, stderr); opts.Animate || !opts.Announce || opts.Symbols.Success != "+" {
		t.Fatalf("unexpected accessible options: %+v", opts)
	}

	fakeTerminals(t, nil)
	if opts := StepOptionsFor(stdout, stdout, stderr); opts.Animate || opts.Announce || opts.Style.Enabled() {
		t.Fatalf("unexpected piped options: %+v", opts)
	}
}

func TestStepAnnouncesOnLiveStream(t *testing.T) {
	out, live := &bytes.Buffer{}, &bytes.Buffer{}

	StartStep(StepOptions{Out: out, Live: live, Announce: true, Symbols: SymbolsFor(false)}, "Creating deploy").Done("Deploy created")

	if live.String() != "Creating deploy...\n" || out.String() != "+ Deploy created\n" {
		t.Fatalf("unexpected streams: live %q, out %q", live.String(), out.String())
	}
}

func TestStepWithEmptyFramesFallsBack(t *testing.T) {
	live := &syncBuffer{}

	st := StartStep(StepOptions{Out: &bytes.Buffer{}, Live: live, Animate: true, Symbols: Symbols{Frames: []string{}}}, "x")
	st.Stop()

	if live.String() == "" {
		t.Fatal("the spinner drew nothing")
	}
}

func TestSpinnerInitialTextIsOneLine(t *testing.T) {
	out := &syncBuffer{}
	s := NewSpinner(out, "Creating\ndeploy")
	s.frames = []string{"|"}
	s.width = func() int { return 80 }
	s.interval = time.Hour

	s.Start()
	s.Stop()

	if got := out.String(); got != clearLine+"| Creating deploy"+clearLine {
		t.Fatalf("unexpected output %q", got)
	}
}
