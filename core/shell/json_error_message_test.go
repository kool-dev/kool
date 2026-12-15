package shell

import (
	"bytes"
	"encoding/json"
	"fmt"
	"testing"
)

// framedError stands in for an API error: Error() is framed for a
// terminal, PlainMessage() is the message alone
type framedError struct{}

func (framedError) Error() string {
	return "\n404 - Database \"x\" not found.\nHint: run kool cloud db list\nError code: database_not_found\n"
}

func (framedError) PlainMessage() string { return `Database "x" not found.` }

func (framedError) ErrorFields() map[string]any {
	return map[string]any{"code": "database_not_found", "hint": "run kool cloud db list"}
}

func jsonError(t *testing.T, err error) map[string]any {
	t.Helper()
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)
	s.Error(err)
	var payload map[string]any
	if decodeErr := json.Unmarshal(output.Bytes(), &payload); decodeErr != nil {
		t.Fatalf("invalid JSON %q: %v", output.String(), decodeErr)
	}
	return payload
}

func TestJSONErrorUsesThePlainMessage(t *testing.T) {
	payload := jsonError(t, framedError{})

	if payload["error"] != `Database "x" not found.` {
		t.Fatalf("error = %q, want the plain message", payload["error"])
	}
	if payload["code"] != "database_not_found" || payload["hint"] != "run kool cloud db list" {
		t.Fatalf("fields lost: %v", payload)
	}
}

func TestJSONErrorKeepsTheWrappingContext(t *testing.T) {
	payload := jsonError(t, fmt.Errorf("deploy failed: %w", framedError{}))

	if payload["error"] != `deploy failed: Database "x" not found.` {
		t.Fatalf("error = %q, want the context and the plain message", payload["error"])
	}
}
