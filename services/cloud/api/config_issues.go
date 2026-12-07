package api

import (
	"fmt"
	"strings"
)

// ConfigIssue is one finding of Kool.dev Cloud's validation of kool.cloud.yml,
// returned before anything is built: an error refuses the deploy (422), a
// warning comes along with a deploy that goes on.
type ConfigIssue struct {
	Severity string `json:"severity"`
	Path     string `json:"path"`
	Message  string `json:"message"`
	Hint     string `json:"hint"`
	File     string `json:"file"`
	Line     int    `json:"line"`
	Column   int    `json:"column"`
	Code     string `json:"code"`

	// WouldFail tells a warning that the panel only reports, for now,
	// although the deploy will fail on it
	WouldFail bool `json:"would_fail"`
}

// IsError tells whether the finding refuses the deploy
func (i ConfigIssue) IsError() bool {
	return i.Severity == "error"
}

// Location is file:line:column, as precise as known, or empty
func (i ConfigIssue) Location() string {
	if i.File == "" {
		return ""
	}

	if i.Line <= 0 {
		return i.File
	}

	if i.Column <= 0 {
		return fmt.Sprintf("%s:%d", i.File, i.Line)
	}

	return fmt.Sprintf("%s:%d:%d", i.File, i.Line, i.Column)
}

// Render formats the finding for the terminal:
//
//	kool.cloud.yml:6:11 services.app.size
//	  `{{ KOOL_APP_SIZE }}` is not in quotes...
//	  hint: Quote it, as in `size: "{{ KOOL_APP_SIZE }}"`.
func (i ConfigIssue) Render() string {
	var b strings.Builder

	head := strings.TrimSpace(strings.Join([]string{i.Location(), i.Path}, " "))
	if head == "" {
		head = i.Code
	}

	b.WriteString(head)
	b.WriteString("\n    ")
	b.WriteString(i.Message)

	if i.Hint != "" {
		b.WriteString("\n    hint: ")
		b.WriteString(i.Hint)
	}

	return b.String()
}

// RenderConfigIssues formats a list of findings, one block per finding,
// each starting with the given marker
func RenderConfigIssues(issues []ConfigIssue, marker string) string {
	blocks := make([]string, 0, len(issues))

	for _, issue := range issues {
		blocks = append(blocks, fmt.Sprintf("  %s %s", marker, issue.Render()))
	}

	return strings.Join(blocks, "\n")
}
