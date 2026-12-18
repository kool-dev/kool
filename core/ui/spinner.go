package ui

import (
	"fmt"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/mattn/go-runewidth"
	"github.com/moby/term"
)

const (
	// spinnerInterval is how often the spinner draws its next frame
	spinnerInterval = 100 * time.Millisecond
	// defaultWidth is taken for a stream that does not tell its width
	defaultWidth = 80
	// clearLine moves to the start of the line and erases it
	clearLine = "\r\x1b[K"
)

// TerminalWidth is the width in columns of the terminal stream writes to,
// or defaultWidth when it is not one or does not tell
func TerminalWidth(stream any) int {
	fd, ok := term.GetFdInfo(stream)
	if !ok {
		return defaultWidth
	}

	size, err := term.GetWinsize(fd)
	if err != nil || size.Width == 0 {
		return defaultWidth
	}

	return int(size.Width)
}

// Spinner redraws one line in a terminal: a frame, a text and, optionally,
// the time since it started. The line is cut to the terminal width in
// columns, so it never wraps and "\r" plus erase-line always clears it.
// It writes nothing at all until Start, so callers create it only when
// AnimationEnabled tells animation is allowed.
type Spinner struct {
	mu       sync.Mutex
	out      io.Writer
	frames   []string
	interval time.Duration
	width    func() int
	now      func() time.Time

	text    string
	elapsed bool
	started time.Time
	frame   int
	drawn   bool
	active  bool
	stop    chan struct{}
	done    chan struct{}
}

// NewSpinner returns a spinner drawing on out (stderr) with the frames this
// terminal renders
func NewSpinner(out io.Writer, text string) *Spinner {
	return &Spinner{
		out:      out,
		frames:   DefaultSymbols().Frames,
		interval: spinnerInterval,
		width:    func() int { return TerminalWidth(out) },
		now:      time.Now,
		text:     oneLine(text),
	}
}

// WithWidth makes the spinner take its terminal width from width
func (s *Spinner) WithWidth(width func() int) *Spinner {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.width = width
	return s
}

// oneLine joins the lines of text, and its runs of spaces, with one space:
// a spinner line must never span two rows
func oneLine(text string) string {
	return strings.Join(strings.Fields(text), " ")
}

// ShowElapsed shows, or stops showing, the time since Start after the
// text, once it reaches a second
func (s *Spinner) ShowElapsed(show bool) *Spinner {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.elapsed = show
	return s
}

// Start draws the first frame and keeps drawing until Stop
func (s *Spinner) Start() {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.active {
		return
	}

	s.active = true
	s.started = s.now()
	s.stop = make(chan struct{})
	s.done = make(chan struct{})
	s.draw()

	go s.run(s.stop, s.done)
}

func (s *Spinner) run(stop <-chan struct{}, done chan<- struct{}) {
	defer close(done)

	ticker := time.NewTicker(s.interval)
	defer ticker.Stop()

	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			s.mu.Lock()
			s.frame = (s.frame + 1) % len(s.frames)
			s.draw()
			s.mu.Unlock()
		}
	}
}

// draw writes the current frame; the caller holds the lock
func (s *Spinner) draw() {
	if !s.active {
		return
	}

	line := s.frames[s.frame] + " " + s.text
	if s.elapsed {
		if since := s.now().Sub(s.started); since >= time.Second {
			line += " " + Clock(since)
		}
	}

	// one column spare: a line filling the last column wraps on some
	// terminals; no "..." where it would not fit, as it would wrap itself
	limit, tail := max(s.width()-1, 1), "..."
	if limit <= runewidth.StringWidth(tail) {
		tail = ""
	}
	line = runewidth.Truncate(line, limit, tail)

	_, _ = fmt.Fprint(s.out, clearLine+line)
	s.drawn = true
}

// clear erases the spinner line; the caller holds the lock
func (s *Spinner) clear() {
	if s.drawn {
		_, _ = fmt.Fprint(s.out, clearLine)
		s.drawn = false
	}
}

// SetText changes what the spinner line says
func (s *Spinner) SetText(text string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.text = oneLine(text)
	s.draw()
}

// Above prints permanent lines: it clears the spinner line, calls print,
// and draws the spinner again below them. print runs holding the spinner's
// lock, so no frame lands between its lines; it must not call the spinner.
func (s *Spinner) Above(print func()) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.clear()
	print()
	s.draw()
}

// Stop stops drawing and erases the spinner line; it may be called more
// than once
func (s *Spinner) Stop() {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return
	}

	s.active = false
	close(s.stop)
	s.clear()
	done := s.done
	s.mu.Unlock()

	<-done
}

// Width is the width of the terminal the spinner draws on
func (s *Spinner) Width() int {
	return s.width()
}

// Active tells whether the spinner is drawing
func (s *Spinner) Active() bool {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.active
}

// Clock formats a duration as a clock: 0:52, 12:05, 1:02:03
func Clock(d time.Duration) string {
	seconds := max(int(d/time.Second), 0)

	if seconds >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", seconds/3600, seconds/60%60, seconds%60)
	}

	return fmt.Sprintf("%d:%02d", seconds/60, seconds%60)
}

// Took formats how long a step took, for its outcome line: "" under two
// seconds (an instant step says nothing), else 3.1s, 45s, 1m05s or 1h02m
func Took(d time.Duration) string {
	switch {
	case d < 2*time.Second:
		return ""
	case d < 10*time.Second:
		return fmt.Sprintf("%.1fs", d.Seconds())
	case d < time.Minute:
		return fmt.Sprintf("%ds", int(d/time.Second))
	case d < time.Hour:
		return fmt.Sprintf("%dm%02ds", int(d/time.Minute), int(d/time.Second)%60)
	}

	return fmt.Sprintf("%dh%02dm", int(d/time.Hour), int(d/time.Minute)%60)
}
