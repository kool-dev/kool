package api

import (
	"net/http"
	"net/url"
	"testing"
)

// A login token is only ever sent to the API it was issued for: a base URL
// changed afterwards (by anything) gets KOOL_API_TOKEN, or nothing
func TestLoginTokenOnlyGoesToItsAPI(t *testing.T) {
	t.Cleanup(func() { SetAuthToken("", "") })

	SetAuthToken("login-token", "https://kool.dev/api/")

	if got := loginTokenFor("https://kool.dev/api"); got != "login-token" {
		t.Errorf("expected the login for its own API; got %q", got)
	}
	for _, other := range []string{"https://evil.example/api", "http://127.0.0.1:8080/api", "https://kool.dev/api/v2", ""} {
		if got := loginTokenFor(other); got != "" {
			t.Errorf("expected no login token for %q; got %q", other, got)
		}
	}

	SetAuthToken("", "")
	if got := loginTokenFor("https://kool.dev/api"); got != "" {
		t.Errorf("expected no login after clearing it; got %q", got)
	}
}

// A redirect to another host, or from https down to http, is not followed:
// the token stays with the API
func TestRedirectsKeepTheTokenHome(t *testing.T) {
	from, _ := url.Parse("https://kool.dev/api/auth/whoami")
	via := []*http.Request{{URL: from}}

	for target, followed := range map[string]bool{
		"https://kool.dev/api/other":      true,
		"http://kool.dev/api/other":       false,
		"https://evil.kool.dev/api/other": false,
		"https://evil.example/api/whoami": false,
	} {
		to, _ := url.Parse(target)
		err := keepCredentialsHome(&http.Request{URL: to}, via)
		if followed && err != nil || !followed && err != http.ErrUseLastResponse {
			t.Errorf("redirect to %s: got %v", target, err)
		}
	}
}
