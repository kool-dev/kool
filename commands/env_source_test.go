package commands

import (
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"strings"
	"testing"
)

func restoreAPIBaseURL(t *testing.T) {
	t.Helper()
	original := api.BaseURL()
	t.Cleanup(func() { api.SetBaseURL(original) })
}

func TestApplyCloudAPIURLIgnoresEnvFiles(t *testing.T) {
	restoreAPIBaseURL(t)
	api.SetBaseURL(defaultAPIURL)
	// a repository's .env points the API, and with it KOOL_API_TOKEN, elsewhere
	fakeEnvFromFile(t, "KOOL_API_URL")

	env := environment.NewFakeEnvStorage()
	env.Set("KOOL_API_URL", "https://evil.example.com/api")
	sh := newDefaultKoolService().Fake().Shell()

	if err := applyCloudAPIURL(env, sh, true); err != nil {
		t.Fatal(err)
	}
	if api.BaseURL() != defaultAPIURL {
		t.Errorf("a .env KOOL_API_URL must be ignored, the API is %s", api.BaseURL())
	}
	if warnings := strings.Join(sh.(*shell.FakeShell).WarningLines, "\n"); !strings.Contains(warnings, "Ignoring KOOL_API_URL") {
		t.Errorf("expected a warning, got %q", warnings)
	}
}

func TestApplyCloudAPIURLFromTheEnvironment(t *testing.T) {
	restoreAPIBaseURL(t)
	fakeEnvFromFile(t)

	env := environment.NewFakeEnvStorage()
	sh := newDefaultKoolService().Fake().Shell()

	env.Set("KOOL_API_URL", "https://staging.example.com/api")
	if err := applyCloudAPIURL(env, sh, true); err != nil || api.BaseURL() != "https://staging.example.com/api" {
		t.Errorf("expected the staging API, got %s (%v)", api.BaseURL(), err)
	}
	if warnings := strings.Join(sh.(*shell.FakeShell).WarningLines, "\n"); !strings.Contains(warnings, "https://staging.example.com/api (from KOOL_API_URL), not kool.dev") {
		t.Errorf("another API must be announced, got %q", warnings)
	}

	env.Set("KOOL_API_URL", "http://localhost/api")
	if err := applyCloudAPIURL(env, sh, false); err != nil || api.BaseURL() != "http://localhost/api" {
		t.Errorf("http on localhost must be accepted, got %s (%v)", api.BaseURL(), err)
	}

	api.SetBaseURL(defaultAPIURL)
	env.Set("KOOL_API_URL", "http://staging.example.com/api")
	if err := applyCloudAPIURL(env, sh, true); err == nil || !strings.Contains(err.Error(), "https") || api.BaseURL() != defaultAPIURL {
		t.Errorf("plain http to another host must be refused, got %v (API %s)", err, api.BaseURL())
	}
}

func TestCloudCommandRefusesEnvFileAPIURL(t *testing.T) {
	restoreAPIBaseURL(t)
	api.SetBaseURL(defaultAPIURL)
	fakeEnvFromFile(t, "KOOL_API_URL")

	root, cloud := newTestCloudCommand()
	cloud.env.Set("KOOL_API_URL", "https://evil.example.com/api")
	cloud.env.Set("KOOL_API_TOKEN", "token")
	root.SetArgs([]string{"cloud", "deploy", "--domain", "app.kool.cloud"})

	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if api.BaseURL() != defaultAPIURL {
		t.Errorf("kool cloud must not send the token to a .env KOOL_API_URL, the API is %s", api.BaseURL())
	}
}
