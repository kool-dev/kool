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
