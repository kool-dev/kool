package shell

import (
	"errors"
	"fmt"
	"kool-dev/kool/core/ui"
	"strings"
)

// ErrorDetail is a labelled line of an error's text form ("Usage", "Help")
type ErrorDetail struct {
	Label string
	Value string
	// Copyable marks a value the user copies (a command, a URL)
	Copyable bool
}

// TextDetailer is an error with details for its text form only, such as
// how to call the command a usage error is about; the JSON error object
// leaves them out
type TextDetailer interface {
	TextDetails() []ErrorDetail
}

// errorText is the text form of err, for a terminal or a log:
//
//	✗ deploy failed: container app exited with code 1
//	  Logs:  https://cloud.example.test/deploys/42
//	  Docs:  https://kool.dev/docs/errors/app-crashloop   (app-crashloop)
//	  Hint:  Check the app logs: kool cloud logs app
//
// The headline is the first line of the message; the rest of the message
// follows, indented. The labelled details come from the fields the error
// carries for the JSON error object (logs_url, docs_url, code, hint) and
// from a TextDetailer; the lines of the message that only repeat one of
// those fields ("Hint: …", "Error code: …", "Logs available at: …") are
// left out, as their detail says it. The hint, what the user can do, comes
// last. Empty when err says nothing at all.
func errorText(err error, symbols ui.Symbols, style ui.Style) string {
	fields := errorFields(err)
	field := func(key string) string {
		value, _ := fields[key].(string)
		return strings.TrimSpace(value)
	}

	var (
		hint, code, docs, logs = field("hint"), field("code"), field("docs_url"), field("logs_url")
		lines                  []string
	)

	for _, line := range strings.Split(strings.ReplaceAll(err.Error(), "\r\n", "\n"), "\n") {
		line = strings.TrimRight(line, " \t")
		trimmed := strings.TrimSpace(line)

		switch {
		case hint != "" && trimmed == "Hint: "+hint:
			continue
		case code != "" && (trimmed == "Error code: "+code || trimmed == fmt.Sprintf("Error code: %s (how to fix it: %s)", code, docs)):
			continue
		case strings.HasPrefix(trimmed, "Logs available at: "):
			url := strings.TrimSpace(strings.TrimPrefix(trimmed, "Logs available at: "))
			if logs == "" {
				logs = url
			}
			if url == logs {
				continue
			}
		}

		lines = append(lines, line)
	}

	headline, body := splitHeadline(lines)

	var details []ErrorDetail
	var detailer TextDetailer
	if errors.As(err, &detailer) {
		details = append(details, detailer.TextDetails()...)
	}
	if logs != "" {
		details = append(details, ErrorDetail{Label: "Logs", Value: logs, Copyable: true})
	}
	switch {
	case docs != "" && code != "":
		details = append(details, ErrorDetail{Label: "Docs", Value: style.Cyan(docs) + "   (" + code + ")"})
	case docs != "":
		details = append(details, ErrorDetail{Label: "Docs", Value: docs, Copyable: true})
	case code != "":
		details = append(details, ErrorDetail{Label: "Code", Value: code})
	}
	if hint != "" {
		details = append(details, ErrorDetail{Label: "Hint", Value: hint})
	}

	if headline == "" && len(details) == 0 {
		return ""
	}

	var b strings.Builder
	b.WriteString(style.Red(symbols.Failure))
	if headline != "" {
		b.WriteString(" " + headline)
	}
	b.WriteString("\n")

	paragraphs := false
	for _, line := range body {
		if line == "" {
			paragraphs = true
			b.WriteString("\n")
			continue
		}
		b.WriteString("  " + line + "\n")
	}

	if len(details) > 0 && paragraphs {
		// a message of several paragraphs: the details are one more
		b.WriteString("\n")
	}

	width := 0
	for _, detail := range details {
		width = max(width, len(detail.Label)+1)
	}
	for _, detail := range details {
		value := detail.Value
		if detail.Copyable {
			value = style.Cyan(value)
		}
		fmt.Fprintf(&b, "  %-*s  %s\n", width, detail.Label+":", value)
	}

	return b.String()
}

// splitHeadline takes the first non-empty line as the headline; the body is
// what follows, with no blank line at its end nor two in a row
func splitHeadline(lines []string) (headline string, body []string) {
	for len(lines) > 0 && strings.TrimSpace(lines[0]) == "" {
		lines = lines[1:]
	}
	if len(lines) == 0 {
		return
	}

	headline, lines = strings.TrimSpace(lines[0]), lines[1:]

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			if len(body) > 0 && body[len(body)-1] == "" {
				continue
			}
			line = ""
		}
		body = append(body, line)
	}

	for len(body) > 0 && body[len(body)-1] == "" {
		body = body[:len(body)-1]
	}

	return
}
