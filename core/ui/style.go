package ui

// Symbols are the marks kool puts in front of a line; color is never the
// only signal, so each meaning has its own mark
type Symbols struct {
	// Success marks a step done, or a command that succeeded
	Success string
	// Failure marks a step or command that failed
	Failure string
	// Warning marks something that needs attention
	Warning string
	// Event marks an event of a longer step (a deploy going to its next stage)
	Event string
	// Ellipsis follows a text that is still going on
	Ellipsis string
	// Frames animate a spinner, in a terminal only
	Frames []string
}

var unicodeSymbols = Symbols{
	Success:  "✓",
	Failure:  "✗",
	Warning:  "!",
	Event:    ">",
	Ellipsis: "…",
	Frames:   []string{"⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"},
}

var asciiSymbols = Symbols{
	Success:  "+",
	Failure:  "x",
	Warning:  "!",
	Event:    ">",
	Ellipsis: "...",
	Frames:   []string{"|", "/", "-", "\\"},
}

// SymbolsFor returns the Unicode symbols, or their ASCII fallbacks
func SymbolsFor(unicode bool) Symbols {
	if unicode {
		return unicodeSymbols
	}

	return asciiSymbols
}

// DefaultSymbols returns the symbols this terminal renders (UnicodeEnabled)
func DefaultSymbols() Symbols {
	return SymbolsFor(UnicodeEnabled())
}

// SGR codes of the 16-color ANSI palette only: the terminal's theme picks
// the actual colors, so contrast follows the user's settings (light or dark
// background) rather than a color hard-coded here
const (
	sgrReset  = "\x1b[0m"
	sgrBold   = "\x1b[1m"
	sgrRed    = "\x1b[31m"
	sgrGreen  = "\x1b[32m"
	sgrYellow = "\x1b[33m"
	sgrCyan   = "\x1b[36m"
)

// Style colors text, or leaves it plain when color is off
type Style struct {
	color bool
}

// NewStyle returns a Style that colors only when color is true
func NewStyle(color bool) Style {
	return Style{color: color}
}

// StyleFor returns the Style for text written to stream (ColorEnabled)
func StyleFor(stream any) Style {
	return NewStyle(ColorEnabled(stream))
}

// Enabled tells whether this Style adds color
func (s Style) Enabled() bool {
	return s.color
}

func (s Style) wrap(code, text string) string {
	if !s.color || text == "" {
		return text
	}

	return code + text + sgrReset
}

// Bold is for headings
func (s Style) Bold(text string) string { return s.wrap(sgrBold, text) }

// Green is for success
func (s Style) Green(text string) string { return s.wrap(sgrGreen, text) }

// Red is for failure
func (s Style) Red(text string) string { return s.wrap(sgrRed, text) }

// Yellow is for warnings
func (s Style) Yellow(text string) string { return s.wrap(sgrYellow, text) }

// Cyan is for what can be copied: a command to run, a URL
func (s Style) Cyan(text string) string { return s.wrap(sgrCyan, text) }
