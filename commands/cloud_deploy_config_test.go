package commands

import (
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestPrintConfigWarnings(t *testing.T) {
	fake := fakeKoolDeploy("")

	fake.printConfigWarnings(nil)

	if fake.shell.(*shell.FakeShell).CalledWarning {
		t.Error("should print nothing without warnings")
	}

	fake.printConfigWarnings([]api.ConfigIssue{
		{Severity: "warning", Path: "services.app.crons", Message: "`crons` is ignored.", Hint: "Did you mean `cron`?", File: "kool.cloud.yml", Line: 9, Column: 5},
	})

	out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	for _, expected := range []string{"1 warning(s)", "kool.cloud.yml:9:5 services.app.crons", "hint: Did you mean `cron`?"} {
		if !strings.Contains(out, expected) {
			t.Errorf("expected %q in the warning output, got:\n%s", expected, out)
		}
	}
}

func TestLoadAndValidateConfigPrintsLocalWarnings(t *testing.T) {
	fake := fakeKoolDeploy("")

	tmpDir := t.TempDir()
	fake.env.Set("PWD", tmpDir)

	mockConfig(tmpDir, t, []byte("services:\n  foo:\n    image: bar\nservice:\n  baz: {}\n"))

	if err := fake.loadAndValidateConfig(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if fake.shell.(*shell.FakeShell).CalledWarning {
		t.Error("local warnings wait for the panel's answer, which may report them itself")
	}

	fake.printLocalWarnings()

	out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	if !strings.Contains(out, "kool.cloud.yml:4:1: `service` is not a kool.cloud.yml key and is ignored") {
		t.Errorf("expected the local warning, got: %s", out)
	}
}

func TestPrintConfigWarningsThatWouldFail(t *testing.T) {
	// a panel validating in warn mode sends the errors it would refuse the
	// deploy for as warnings that would fail: the header must say so
	fake := fakeKoolDeploy("")

	fake.printConfigWarnings([]api.ConfigIssue{
		{Severity: "warning", Path: "services.app.crons", Message: "`crons` is ignored.", File: "kool.cloud.yml", Line: 9, Column: 5},
		{Severity: "warning", Path: "services.app.size", Message: "This will make the deploy fail: `huge` is not a container size.", File: "kool.cloud.yml", Line: 6, Column: 11, WouldFail: true},
	})

	out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	if !strings.Contains(out, "kool.cloud.yml has 2 warning(s); the deploy goes on, but will most likely fail:\n") {
		t.Errorf("expected the header to say the deploy will most likely fail, got:\n%s", out)
	}

	// only warnings: the deploy goes on, and nothing says it will fail
	fake = fakeKoolDeploy("")
	fake.printConfigWarnings([]api.ConfigIssue{
		{Severity: "warning", Path: "services.app.crons", Message: "`crons` is ignored.", File: "kool.cloud.yml", Line: 9, Column: 5},
	})

	out = fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...)

	if !strings.Contains(out, "kool.cloud.yml has 1 warning(s); the deploy goes on:\n") || strings.Contains(out, "fail") {
		t.Errorf("unexpected header for plain warnings:\n%s", out)
	}
}

func TestPrintConfigWarningsNamesTheirFiles(t *testing.T) {
	cases := []struct {
		files    []string
		expected string
	}{
		{[]string{"kool.cloud.yml", "kool.cloud.yml"}, "kool.cloud.yml has 2 warning(s)"},
		{[]string{"kool.cloud.yml", "kool.cloud.prod.yml"}, "kool.cloud.yml and kool.cloud.prod.yml have 2 warning(s)"},
		{[]string{"a.yml", "", "b.yml", "c.yml", "a.yml"}, "a.yml, b.yml and c.yml have 5 warning(s)"},
		// none in a file (such as a domain): the config file read
		{[]string{"", ""}, "kool.cloud.yml has 2 warning(s)"},
	}

	for _, c := range cases {
		fake := fakeKoolDeploy("")

		var warnings []api.ConfigIssue
		for _, file := range c.files {
			warnings = append(warnings, api.ConfigIssue{Severity: "warning", Path: "services", Message: "m", File: file})
		}

		fake.printConfigWarnings(warnings)

		if out := fmt.Sprint(fake.shell.(*shell.FakeShell).WarningOutput...); !strings.HasPrefix(out, c.expected+"; the deploy goes on:\n") {
			t.Errorf("expected %q to head the warnings, got:\n%s", c.expected, out)
		}
	}
}

// fakeCreatePanel answers deploy/create with createBody (and status), a
// deploy that starts and succeeds right away otherwise
func fakeCreatePanel(t *testing.T, status int, createBody string) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Path {
		case "/deploy/create":
			w.WriteHeader(status)
			_, _ = w.Write([]byte(createBody))
		case "/deploy/start":
			_, _ = w.Write([]byte(`{"id":42,"status":"deploying"}`))
		case "/deploy/42/status":
			_, _ = w.Write([]byte(`{"id":42,"status":"success"}`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))

	api.SetBaseURL(server.URL)
	t.Cleanup(func() {
		server.Close()
		api.SetBaseURL("https://kool.dev/api")
	})

	return server
}

// executeAgainstPanel runs kool cloud deploy against a fake panel, for a
// kool.cloud.yml with a local warning (an unknown key) and nothing to build
func executeAgainstPanel(t *testing.T, status int, createBody string) (*shell.FakeShell, error) {
	t.Helper()

	fakeCreatePanel(t, status, createBody)
	t.Setenv("KOOL_API_TOKEN", "fake-token")

	tmpDir := t.TempDir()
	mockConfig(tmpDir, t, []byte("services:\n  app:\n    image: nginx\nservice:\n  baz: {}\n"))
	if err := os.WriteFile(filepath.Join(tmpDir, "docker-compose.yml"), []byte("services:\n  app:\n    image: nginx\n"), os.ModePerm); err != nil {
		t.Fatal(err)
	}

	fake := fakeKoolDeploy(tmpDir)
	fake.env.Set("PWD", tmpDir)
	fakeShell := fake.shell.(*shell.FakeShell)
	fakeShell.MockOutStream = io.Discard

	err := fake.Execute(nil)

	return fakeShell, err
}

func TestExecuteWarningsFromOldAndNewPanels(t *testing.T) {
	const localWarning = "`service` is not a kool.cloud.yml key and is ignored"

	created := func(warnings string) string {
		body := `{"deploy":{"id":42,"status":"building","url":"https://app.example.com","environment":{"name":"app"}},"logs_url":""`
		if warnings != "" {
			body += `,"warnings":` + warnings
		}
		return body + "}"
	}

	cases := []struct {
		name          string
		body          string
		expectLocal   bool
		expectedPanel string
	}{
		// a panel that does not validate the config: no warnings key at all,
		// or null; the CLI's own findings are printed
		{"warnings missing", created(""), true, ""},
		{"warnings null", created("null"), true, ""},
		// a panel that validates it and found nothing: nothing is printed,
		// not even the CLI's findings, which the panel would have reported
		{"warnings empty", created("[]"), false, ""},
		{"panel warnings", created(`[{"severity":"warning","path":"service","message":"` + "`service`" + ` is ignored.","hint":null,"file":"kool.cloud.yml","line":4,"column":1,"code":"unknown_key","would_fail":false}]`), false, "kool.cloud.yml has 1 warning(s); the deploy goes on:"},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			fakeShell, err := executeAgainstPanel(t, http.StatusCreated, c.body)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			out := fmt.Sprint(fakeShell.WarningOutput...)

			if c.expectLocal != strings.Contains(out, localWarning) {
				t.Errorf("expected the local warning printed: %v; got:\n%s", c.expectLocal, out)
			}

			if c.expectedPanel != "" && !strings.Contains(out, c.expectedPanel) {
				t.Errorf("expected %q; got:\n%s", c.expectedPanel, out)
			}

			if c.expectedPanel == "" && !c.expectLocal && fakeShell.CalledWarning {
				t.Errorf("expected no warning; got:\n%s", out)
			}
		})
	}
}

func TestExecuteRefusedConfigListsPanelIssuesOnly(t *testing.T) {
	const localWarning = "`service` is not a kool.cloud.yml key and is ignored"

	// a panel that validates the config lists everything in its 422
	refused := `{"message":"kool.cloud.yml has 1 error that would make this deploy fail.","errors":{"services.app.size":["kool.cloud.yml:3:11: bad size"]},` +
		`"issues":[{"severity":"error","path":"services.app.size","message":"bad size","hint":null,"file":"kool.cloud.yml","line":3,"column":11,"code":"size","would_fail":true}]}`

	fakeShell, err := executeAgainstPanel(t, http.StatusUnprocessableEntity, refused)

	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || len(apiErr.Issues) != 1 {
		t.Fatalf("expected the API error with its issues; got %v", err)
	}

	if fakeShell.CalledWarning && strings.Contains(fmt.Sprint(fakeShell.WarningOutput...), localWarning) {
		t.Error("the local warnings must not be printed when the panel listed the issues")
	}

	// one that does not: the CLI's own findings are printed along the error
	fakeShell, err = executeAgainstPanel(t, http.StatusUnprocessableEntity, `{"message":"invalid","errors":{"domain":["bad"]}}`)
	if err == nil {
		t.Fatal("expected an error")
	}

	if !strings.Contains(fmt.Sprint(fakeShell.WarningOutput...), localWarning) {
		t.Error("expected the local warnings printed for a panel that does not validate the config")
	}
}

func TestListsConfigIssues(t *testing.T) {
	listed := &api.ErrAPI{Status: 422, Message: "invalid", Issues: []api.ConfigIssue{{Severity: "error", Message: "bad"}}}

	cases := map[string]struct {
		err      error
		expected bool
	}{
		"issues":                  {listed, true},
		"empty issues":            {&api.ErrAPI{Status: 422, Issues: []api.ConfigIssue{}}, true},
		"wrapped issues":          {fmt.Errorf("with more about it: %w", listed), true},
		"no issues (older panel)": {&api.ErrAPI{Status: 422, Message: "invalid"}, false},
		"not an API error":        {errors.New("connection refused"), false},
		"wrapped with fields":     {shell.FieldsError{Err: listed, Fields: map[string]string{"code": "invalid-config"}}, true},
		"fields of the API error": {apiErrorWithFields(&api.ErrAPI{Status: 422, Code: "invalid-config", Issues: []api.ConfigIssue{}}), true},
	}

	for name, c := range cases {
		if got := listsConfigIssues(c.err); got != c.expected {
			t.Errorf("%s: expected %v; got %v", name, c.expected, got)
		}
	}
}
