package api

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// callAgainst runs one DoCall against a test server answering with the
// given status, headers and body, as CLI version 3.9.0
func callAgainst(t *testing.T, status int, headers map[string]string, body string) (sentVersion string, err error) {
	t.Helper()

	e := newFakeDefaultEndpoint("GET")
	e.env.Set("KOOL_API_TOKEN", "fake token")

	oldHTTPRequester, oldAPIBaseURL, oldVersion := httpRequester, apiBaseURL, cliVersion
	t.Cleanup(func() {
		httpRequester, apiBaseURL, cliVersion = oldHTTPRequester, oldAPIBaseURL, oldVersion
	})

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		sentVersion = r.Header.Get("x-kool-cli-version")
		for k, v := range headers {
			w.Header().Set(k, v)
		}
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(server.Close)

	httpRequester, apiBaseURL, cliVersion = server.Client(), server.URL, "3.9.0"

	e.SetPath("deploy/1/status")
	e.SetResponseReceiver(&struct{}{})

	err = e.DoCall()
	return
}

func TestDoCallCLITooOld(t *testing.T) {
	sent, err := callAgainst(t, http.StatusUpgradeRequired, map[string]string{MinCLIVersionHeader: "3.10.0"},
		`{"message":"kool CLI 3.9.0 is too old for Kool Cloud: version 3.10.0 or later is required.","code":"cli-too-old","hint":"Upgrade the kool CLI.","docs_url":"https://kool.dev/errors/cli-too-old","min_version":"3.10.0"}`)

	if sent != "3.9.0" {
		t.Errorf("expected the CLI version header, got %q", sent)
	}

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected an API error, got %T %v", err, err)
	}
	if !apiErr.IsCLITooOld() || apiErr.MinVersion != "3.10.0" || apiErr.CurrentVersion != "3.9.0" {
		t.Errorf("unexpected 426 error: %+v", apiErr)
	}

	msg := err.Error()
	for _, want := range []string{
		"426 - kool CLI 3.9.0 is too old for Kool Cloud",
		"Kool.dev Cloud needs kool CLI 3.10.0 or later (this is 3.9.0).",
		"Hint: Upgrade the kool CLI.",
		"Error code: cli-too-old (how to fix it: https://kool.dev/errors/cli-too-old)",
	} {
		if !strings.Contains(msg, want) {
			t.Errorf("missing %q in:\n%s", want, msg)
		}
	}

	fields := apiErr.ErrorFields()
	for k, want := range map[string]string{
		"code": "cli-too-old", "min_version": "3.10.0", "current_version": "3.9.0",
		"docs_url": "https://kool.dev/errors/cli-too-old", "http_status": "426", "hint": "Upgrade the kool CLI.",
	} {
		if fields[k] != want {
			t.Errorf("field %s: expected %q, got %q", k, want, fields[k])
		}
	}
}

func TestDoCallCLITooOldWithoutBody(t *testing.T) {
	// a 426 with only the header (or a body that is not JSON) still says
	// what to do
	for name, body := range map[string]string{"empty": "", "html": "<html>Upgrade Required</html>", "empty object": "{}"} {
		t.Run(name, func(t *testing.T) {
			_, err := callAgainst(t, http.StatusUpgradeRequired, map[string]string{MinCLIVersionHeader: "3.11.0"}, body)

			var apiErr *ErrAPI
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected an API error, got %T %v", err, err)
			}
			if apiErr.MinVersion != "3.11.0" || apiErr.Code != CodeCLITooOld || apiErr.DocsURL == "" || apiErr.Hint == "" || apiErr.Message == "" {
				t.Errorf("expected the defaults filled in, got %+v", apiErr)
			}
			if !strings.Contains(err.Error(), "needs kool CLI 3.11.0 or later (this is 3.9.0)") {
				t.Errorf("unexpected message:\n%s", err.Error())
			}
		})
	}
}

func TestDoCallCLITooOldWithoutVersion(t *testing.T) {
	_, err := callAgainst(t, http.StatusUpgradeRequired, nil, `{"message":"too old"}`)

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected an API error, got %T %v", err, err)
	}
	if strings.Contains(err.Error(), "or later") {
		t.Errorf("no version line expected without a minimum version:\n%s", err.Error())
	}
	if _, has := apiErr.ErrorFields()["min_version"]; has {
		t.Error("no min_version field expected without a minimum version")
	}
	if apiErr.Code != CodeCLITooOld {
		t.Errorf("expected code %s, got %q", CodeCLITooOld, apiErr.Code)
	}
}

func TestDoCallOtherErrorsAreNotTooOld(t *testing.T) {
	_, err := callAgainst(t, http.StatusInternalServerError, nil, "not json")
	if err == nil || !strings.Contains(err.Error(), "parse error") {
		t.Errorf("a non-JSON 500 must stay an unexpected response, got %v", err)
	}

	_, err = callAgainst(t, http.StatusNotFound, nil, `{"message":"not found"}`)
	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.IsCLITooOld() || apiErr.Code != "" || apiErr.Hint != "" {
		t.Errorf("a 404 must not look like a CLI too old: %+v", apiErr)
	}
	if apiErr.ErrorFields()["http_status"] != "404" {
		t.Errorf("expected the HTTP status field, got %v", apiErr.ErrorFields())
	}
}
