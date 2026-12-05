package api

import (
	"testing"
)

func TestDefinedErrors(t *testing.T) {
	errs := map[string]error{
		"ErrBadAPIServer":       ErrBadAPIServer,
		"ErrDeployFailed":       ErrDeployFailed,
		"ErrUnauthorized":       ErrUnauthorized,
		"ErrPayloadValidation":  ErrPayloadValidation,
		"ErrBadResponseStatus":  ErrBadResponseStatus,
		"ErrUnexpectedResponse": ErrUnexpectedResponse,
		"ErrMissingToken":       ErrMissingToken,
	}

	for e, v := range errs {
		if v == nil {
			t.Errorf("default error not defined: %s", e)
		}
	}
}

func TestApiErr(t *testing.T) {
	err := &ErrAPI{Status: 100, Message: "message"}

	if err.Error() != "\n100 - message\n" {
		t.Errorf("unexpected error message: %s", err.Error())
	}

	// a failure the API classified carries its hint, code and docs page
	classified := &ErrAPI{Status: 500, Message: "Unable to connect to the server: dial tcp 203.0.113.9:6443: i/o timeout",
		Hint: "Kool could not reach your cluster.", Code: "cluster-unreachable", DocsURL: "https://kool.dev/errors/cluster-unreachable"}

	expected := "\n500 - Unable to connect to the server: dial tcp 203.0.113.9:6443: i/o timeout\n" +
		"Hint: Kool could not reach your cluster.\n" +
		"Error code: cluster-unreachable (how to fix it: https://kool.dev/errors/cluster-unreachable)\n"
	if classified.Error() != expected {
		t.Errorf("unexpected classified error message: %q", classified.Error())
	}

	err.Errors = map[string]interface{}{
		"foo": []interface{}{"bar"},
	}

	if err.Error() != "\n100 - message\n\n\tfoo > bar\n" {
		t.Errorf("unexpected error message: %s", err.Error())
	}

	// a classified failure keeps its hint and code next to the field errors
	classified.Errors = map[string]interface{}{}
	if classified.Error() != "\n500 - Unable to connect to the server: dial tcp 203.0.113.9:6443: i/o timeout\n\n\n"+
		"Hint: Kool could not reach your cluster.\n"+
		"Error code: cluster-unreachable (how to fix it: https://kool.dev/errors/cluster-unreachable)\n" {
		t.Errorf("unexpected classified error message with errors: %q", classified.Error())
	}
}
