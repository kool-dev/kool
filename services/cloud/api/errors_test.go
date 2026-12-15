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
	classified.Errors = map[string]interface{}{"cluster": []interface{}{"unreachable"}}
	if classified.Error() != "\n500 - Unable to connect to the server: dial tcp 203.0.113.9:6443: i/o timeout\n\n\tcluster > unreachable\n"+
		"Hint: Kool could not reach your cluster.\n"+
		"Error code: cluster-unreachable (how to fix it: https://kool.dev/errors/cluster-unreachable)\n" {
		t.Errorf("unexpected classified error message with errors: %q", classified.Error())
	}
}

func TestApiErrSortsKeysAndToleratesNonListMessages(t *testing.T) {
	err := &ErrAPI{Status: 422, Message: "invalid", Errors: map[string]interface{}{
		"b":     "plain",
		"a":     []interface{}{"first", "second"},
		"empty": []interface{}{},
		"num":   []interface{}{float64(42)},
		"bool":  true,
	}}

	expected := "\n422 - invalid\n\n\ta > first\n\tb > plain\n\tbool > true\n\tempty > \n\tnum > 42\n"

	if err.Error() != expected {
		t.Errorf("unexpected error message: %q", err.Error())
	}
}

func TestApiErrRendersConfigIssues(t *testing.T) {
	err := &ErrAPI{
		Status:  422,
		Message: "kool.cloud.yml has 1 error that would make this deploy fail.",
		Errors: map[string]interface{}{
			"services.app.size": []interface{}{"kool.cloud.yml:6:11: bad size"},
		},
		Issues: []ConfigIssue{
			{Severity: "error", Path: "services.app.size", Message: "`huge` is not a container size.", Hint: "Use one of micro, small.", File: "kool.cloud.yml", Line: 6, Column: 11, Code: "size"},
			{Severity: "warning", Path: "services.app.enviroment", Message: "`enviroment` is ignored.", Hint: "Did you mean `environment`?", File: "kool.cloud.yml", Line: 7, Column: 5},
		},
	}

	expected := "\n422 - kool.cloud.yml has 1 error that would make this deploy fail.\n\n" +
		"  ✗ kool.cloud.yml:6:11 services.app.size\n" +
		"    `huge` is not a container size.\n" +
		"    hint: Use one of micro, small.\n" +
		"\nWarnings:\n" +
		"  ! kool.cloud.yml:7:5 services.app.enviroment\n" +
		"    `enviroment` is ignored.\n" +
		"    hint: Did you mean `environment`?\n"

	if err.Error() != expected {
		t.Errorf("unexpected error message:\n%s\nexpected:\n%s", err.Error(), expected)
	}
}

func TestConfigIssueLocation(t *testing.T) {
	cases := map[string]ConfigIssue{
		"":                   {},
		"kool.cloud.yml":     {File: "kool.cloud.yml"},
		"kool.cloud.yml:3":   {File: "kool.cloud.yml", Line: 3},
		"kool.cloud.yml:3:7": {File: "kool.cloud.yml", Line: 3, Column: 7},
	}

	for expected, issue := range cases {
		if issue.Location() != expected {
			t.Errorf("expected location %q, got %q", expected, issue.Location())
		}
	}

	if (ConfigIssue{Severity: "warning", Code: "invalid_domain", Message: "bad"}).Render() != "invalid_domain\n    bad" {
		t.Error("an issue without file nor path should be headed by its code")
	}
}

func TestErrAPIPlainMessage(t *testing.T) {
	plain := &ErrAPI{Status: 404, Message: "Database \"x\" not found.", Hint: "run kool cloud db list", Code: "database_not_found"}
	if got := plain.PlainMessage(); got != `Database "x" not found.` {
		t.Fatalf("PlainMessage() = %q", got)
	}

	withFields := &ErrAPI{Status: 422, Message: "The given data was invalid.", Errors: map[string]interface{}{
		"name":   []interface{}{"The name is taken."},
		"engine": []interface{}{"The engine is invalid."},
	}}
	if got := withFields.PlainMessage(); got != "The given data was invalid.\nengine > The engine is invalid.\nname > The name is taken." {
		t.Fatalf("PlainMessage() = %q", got)
	}

	empty := &ErrAPI{Status: 500}
	if got := empty.PlainMessage(); got == "" {
		t.Fatal("PlainMessage() of an error with no message must not be empty")
	}
}
