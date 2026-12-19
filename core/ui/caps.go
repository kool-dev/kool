// Package ui decides how kool talks to a terminal: whether a stream is one,
// whether it may carry color or animation, which symbols to use, and how a
// wait is shown. Commands ask it instead of checking terminals themselves,
// so that every rule below holds everywhere:
//
//   - nothing but plain text without a terminal: no ANSI codes, no
//     carriage-return redraws, no spinner frames (agents, CI, pipes),
//     unless CLICOLOR_FORCE asks for color;
//   - no color with NO_COLOR set, or TERM=dumb. CLICOLOR_FORCE asks for
//     color without a terminal too (NO_COLOR still wins), and nothing else:
//     no animation, no prompts;
//   - no animation unless both stdout and stderr are terminals, and never
//     with TERM=dumb or KOOL_ACCESSIBLE set (screen readers read spinner
//     frames aloud);
//   - animation draws on stderr only, so stdout keeps the results.
package ui

import (
	"os"
	"runtime"
	"strings"

	"github.com/moby/term"
)

// AccessibleEnv names the variable that turns off animation and non-ASCII
// symbols, for screen readers and braille displays
const AccessibleEnv = "KOOL_ACCESSIBLE"

// isTerminal tells whether a stream is a terminal; a variable so tests can
// fake one
var isTerminal = func(stream any) bool {
	_, ok := term.GetFdInfo(stream)
	return ok
}

// lookupEnv reads the environment; a variable so tests can fake it
var lookupEnv = os.LookupEnv

// goos is the operating system kool runs on; a variable so tests can fake it
var goos = runtime.GOOS

// IsTerminal tells whether every given stream is a terminal
func IsTerminal(streams ...any) bool {
	for _, stream := range streams {
		if stream == nil || !isTerminal(stream) {
			return false
		}
	}

	return len(streams) > 0
}

// ColorForceEnv names the variable that asks for color when the output is
// not a terminal (https://bixense.com/clicolors/)
const ColorForceEnv = "CLICOLOR_FORCE"

// ColorEnabled tells whether stream may carry ANSI colors: never with
// NO_COLOR set (set at all, even empty, as kool always read it); always
// with CLICOLOR_FORCE set to anything but "" or "0", as the user asked for
// color in a pipe or a log; otherwise only on a terminal, and not with
// TERM=dumb
func ColorEnabled(stream any) bool {
	if _, noColor := lookupEnv("NO_COLOR"); noColor {
		return false
	}

	if ColorForced() {
		return true
	}

	return !dumbTerminal() && IsTerminal(stream)
}

// ColorForced tells whether CLICOLOR_FORCE asks for color without a
// terminal. It only ever adds color: animation and prompts still need a
// terminal, and NO_COLOR still turns color off (ColorEnabled).
func ColorForced() bool {
	value, _ := lookupEnv(ColorForceEnv)
	value = strings.TrimSpace(value)

	return value != "" && value != "0"
}

// AnimationEnabled tells whether a spinner may redraw a line: stdout and
// stderr (where it draws) are both terminals, TERM is not dumb and
// KOOL_ACCESSIBLE is not set
func AnimationEnabled(stdout, stderr any) bool {
	return !Accessible() && !dumbTerminal() && IsTerminal(stdout, stderr)
}

// Accessible tells whether KOOL_ACCESSIBLE asks for output without
// animation or non-ASCII symbols
func Accessible() bool {
	value, set := lookupEnv(AccessibleEnv)
	if !set {
		return false
	}

	switch strings.ToLower(strings.TrimSpace(value)) {
	case "", "0", "false", "no", "off":
		return false
	}

	return true
}

// UnicodeEnabled tells whether symbols such as ✓ and the braille spinner
// render: everywhere but a legacy Windows console (outside Windows Terminal
// and VS Code), TERM=dumb and KOOL_ACCESSIBLE
func UnicodeEnabled() bool {
	if Accessible() || dumbTerminal() {
		return false
	}

	if goos != "windows" {
		return true
	}

	for _, key := range []string{"WT_SESSION", "TERM_PROGRAM"} {
		if value, _ := lookupEnv(key); value != "" {
			return true
		}
	}

	return false
}

// dumbTerminal tells whether TERM says the terminal understands no escape
// sequences
func dumbTerminal() bool {
	value, _ := lookupEnv("TERM")
	return strings.EqualFold(strings.TrimSpace(value), "dumb")
}
