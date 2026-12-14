package commands

import (
	"encoding/json"
	"testing"
)

// assertOneJSONObject checks that a command's stdout, in JSON output mode,
// is exactly one JSON object and nothing else, and decodes it into out
func assertOneJSONObject(t *testing.T, lines []string, out any) {
	t.Helper()

	if len(lines) != 1 {
		t.Fatalf("expected exactly one line of JSON on stdout, got %d: %q", len(lines), lines)
	}

	var object map[string]any
	if err := json.Unmarshal([]byte(lines[0]), &object); err != nil {
		t.Fatalf("stdout is not one JSON object: %v\n%s", err, lines[0])
	}

	if out != nil {
		if err := json.Unmarshal([]byte(lines[0]), out); err != nil {
			t.Fatalf("unexpected JSON shape: %v\n%s", err, lines[0])
		}
	}
}
