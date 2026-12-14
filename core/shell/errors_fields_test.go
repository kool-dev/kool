package shell

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
)

func TestJSONErrorCarriesErrorFields(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)

	// fields survive wrapping, including an exit code wrapper
	described := FieldsError{Err: errors.New("deploy failed: boom"), Fields: map[string]string{
		"code": "out-of-memory", "hint": "give it a bigger size", "docs_url": "https://kool.dev/errors/out-of-memory",
		"logs_url": "", "error": "must not replace the error",
	}}
	s.Error(ErrExitable{Err: fmt.Errorf("wrapped: %w", described), Code: 1})

	var payload map[string]interface{}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("invalid diagnostic %q: %v", output.String(), err)
	}

	if payload["error"] != "wrapped: deploy failed: boom" || payload["code"] != "out-of-memory" ||
		payload["hint"] != "give it a bigger size" || payload["docs_url"] != "https://kool.dev/errors/out-of-memory" {
		t.Errorf("unexpected error object: %v", payload)
	}

	if _, has := payload["logs_url"]; has {
		t.Errorf("expected empty fields to be left out: %v", payload)
	}

	if _, has := payload["suggestions"]; !has {
		t.Errorf("expected suggestions to stay: %v", payload)
	}
}

func TestErrorFieldsDoNotChangeTextOutput(t *testing.T) {
	err := FieldsError{Err: errors.New("deploy failed: boom"), Fields: map[string]string{"code": "x"}}

	if err.Error() != "deploy failed: boom" || !errors.Is(err, err.Err) {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestJSONErrorCarriesErrorFlags(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)

	s.Error(FieldsError{Err: errors.New("deploy failed"), Fields: map[string]string{"side": "cluster"},
		Flags: map[string]bool{"stalled": false, "error": true}})

	var payload map[string]interface{}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("invalid diagnostic %q: %v", output.String(), err)
	}

	if payload["side"] != "cluster" || payload["stalled"] != false || payload["error"] != "deploy failed" {
		t.Errorf("unexpected error object: %v", payload)
	}
}

// apiLikeError carries fields of its own, as an API error does
type apiLikeError struct{ code string }

func (e *apiLikeError) Error() string { return "426 - too old" }

func (e *apiLikeError) ErrorFields() map[string]any {
	return map[string]any{"code": e.code, "min_version": "3.11.0", "hint": "", "http_status": 426}
}

func TestJSONErrorCarriesFieldsOfAnyErrorFielder(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)

	// an outer FieldsError wins over the wrapped error's own fields
	s.Error(FieldsError{
		Err:    fmt.Errorf("calling the API: %w", &apiLikeError{code: "cli-too-old"}),
		Fields: map[string]string{"logs_url": "https://example.test/logs", "code": "outer"},
	})

	var payload map[string]interface{}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("invalid diagnostic %q: %v", output.String(), err)
	}

	if payload["code"] != "outer" || payload["min_version"] != "3.11.0" || payload["logs_url"] != "https://example.test/logs" ||
		payload["http_status"] != float64(426) {
		t.Errorf("unexpected error object: %v", payload)
	}
	if _, has := payload["hint"]; has {
		t.Errorf("empty fields must be left out: %v", payload)
	}
}

func TestJSONErrorHTTPStatusIsANumber(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)

	s.Error(fmt.Errorf("calling the API: %w", &apiLikeError{code: "cli-too-old"}))

	if !bytes.Contains(output.Bytes(), []byte(`"http_status":426`)) {
		t.Errorf("expected http_status as a JSON number, got %s", output.String())
	}
}

func TestJSONErrorFieldsFollowErrorsJoin(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")
	s := NewShell()
	var output bytes.Buffer
	s.SetErrStream(&output)

	joined := errors.Join(
		errors.New("first failure"),
		fmt.Errorf("second: %w", &apiLikeError{code: "cli-too-old"}),
		FieldsError{Err: errors.New("third"), Fields: map[string]string{"code": "later", "logs_url": "https://example.test/logs"}},
	)
	s.Error(fmt.Errorf("deploy: %w", joined))

	var payload map[string]interface{}
	if err := json.Unmarshal(output.Bytes(), &payload); err != nil {
		t.Fatalf("invalid diagnostic %q: %v", output.String(), err)
	}

	// the first joined error with a code wins; fields only a later one has are kept
	if payload["code"] != "cli-too-old" || payload["min_version"] != "3.11.0" || payload["logs_url"] != "https://example.test/logs" {
		t.Errorf("expected the fields of every joined error, got %v", payload)
	}
}
