package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/auth"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

const (
	testLoginToken   = "login-token-secret"
	testProjectToken = "project-token-from-dotenv"
)

// fakeCloudAPI is a Kool.dev Cloud with the login endpoints, whoami, logout
// and db list, that records what it was asked
type fakeCloudAPI struct {
	mu          sync.Mutex
	polls       int
	revoked     []string
	dbListAuth  []string
	dbListTeam  []string
	startedWith string

	// whoamiExpiresAt is the token expiry whoami answers, as JSON
	whoamiExpiresAt string
}

func (f *fakeCloudAPI) handler(t *testing.T) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		defer f.mu.Unlock()

		w.Header().Set("Content-Type", "application/json")
		bearer := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")

		switch {
		case r.Method == "POST" && r.URL.Path == "/api/auth/device":
			if bearer != "" {
				t.Errorf("the device start must be anonymous; got a token")
			}
			_ = r.ParseForm()
			f.startedWith = r.PostForm.Get("hostname")
			_, _ = io.WriteString(w, `{"device_code":"kld_abc","user_code":"WDJB-MJHT","verification_uri":"http://`+r.Host+`/cli/login","expires_in":600,"interval":5,"token_lifetime_days":90}`)

		case r.Method == "POST" && r.URL.Path == "/api/auth/device/token":
			f.polls++
			switch f.polls {
			case 1:
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"authorization_pending","error_description":"waiting"}`)
			case 2:
				w.WriteHeader(400)
				_, _ = io.WriteString(w, `{"error":"slow_down","error_description":"slow","interval":10}`)
			default:
				expires := time.Now().Add(90 * 24 * time.Hour).UTC().Format(time.RFC3339)
				_, _ = io.WriteString(w, `{"access_token":"`+testLoginToken+`","token_type":"Bearer","token_id":7,"token_name":"kool CLI login on test-box","expires_at":"`+expires+`","user":{"name":"Dev","email":"dev@example.com"}}`)
			}

		case r.Method == "GET" && r.URL.Path == "/api/auth/whoami":
			if bearer != testLoginToken {
				w.WriteHeader(401)
				_, _ = io.WriteString(w, `{"message":"Unauthenticated."}`)
				return
			}
			_, _ = io.WriteString(w, `{"user":{"id":1,"name":"Dev","email":"dev@example.com"},"token":{"id":7,"name":"kool CLI login on test-box","kind":"user","scope":"All your teams","permissions":["*"],"expires_at":`+f.whoamiExpiresAt+`},"teams":[{"id":3,"name":"Acme","role":"owner","projects":[{"id":12,"name":"api"}]},{"id":4,"name":"Client","role":"member","projects":[]}]}`)

		case r.Method == "GET" && r.URL.Path == "/api/db/list":
			f.dbListAuth = append(f.dbListAuth, bearer)
			f.dbListTeam = append(f.dbListTeam, r.Header.Get(api.TeamHeader))
			_, _ = io.WriteString(w, `[{"id":9,"kind":"managed","name":"db-main","engine":"mysql","status":"running","cluster":"byoc-1","team_id":4,"team":"Client"}]`)

		case r.Method == "DELETE" && r.URL.Path == "/api/auth/token":
			f.revoked = append(f.revoked, bearer)
			w.WriteHeader(204)

		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	})
}

// newTestAuthRoot wires kool cloud with login, whoami, logout and db list,
// against a fake environment whose HOME is a temporary directory
func newTestAuthRoot(t *testing.T, env environment.EnvStorage) (root *cobra.Command, stdout, stderr, dbOut *bytes.Buffer) {
	// each command starts in text mode, as a new process would
	env.Set("KOOL_OUTPUT", "")

	cloud := NewCloud()
	cloud.env = env
	stdout, stderr, dbOut = new(bytes.Buffer), new(bytes.Buffer), new(bytes.Buffer)
	cloud.Shell().SetOutStream(stdout)
	cloud.Shell().SetErrStream(stderr)

	cloudCmd := NewCloudCommand(cloud)
	cloudCmd.AddCommand(NewCloudLoginCommand(cloud))
	cloudCmd.AddCommand(NewCloudLogoutCommand(cloud))
	cloudCmd.AddCommand(NewCloudWhoamiCommand(cloud))

	list := NewKoolCloudDBList()
	db := &cobra.Command{Use: "db"}
	db.AddCommand(NewCloudDBListCommand(list))
	cloudCmd.AddCommand(db)

	root = &cobra.Command{Use: "kool", PersistentPreRunE: func(*cobra.Command, []string) error { return nil }, SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(cloudCmd)
	// the db commands write where cobra says (DefaultCommandRunFunction)
	root.SetOut(dbOut)
	root.SetErr(io.Discard)

	return
}

// testAuthEnv is the process environment (which the shell and the API
// client read), with every variable the commands use restored after the test
func testAuthEnv(t *testing.T, home string) environment.EnvStorage {
	for _, key := range []string{"KOOL_API_TOKEN", "KOOL_OUTPUT", "KOOL_API_URL", "KOOL_DEPLOY_DOMAIN", "KOOL_CLOUD_TEAM", "KOOL_CLOUD_PROJECT", "SSH_CONNECTION", "SSH_TTY"} {
		t.Setenv(key, "")
	}
	t.Setenv("HOME", home)

	return environment.NewEnvStorage()
}

func withFakeCloudAPI(t *testing.T) *fakeCloudAPI {
	fake := &fakeCloudAPI{whoamiExpiresAt: "null"}
	server := httptest.NewServer(fake.handler(t))

	oldURL, oldWait, oldBrowser, oldHost := api.BaseURL(), authWait, authOpenBrowser, authHostname
	api.SetBaseURL(server.URL + "/api")
	authWait = func(time.Duration) <-chan time.Time {
		c := make(chan time.Time, 1)
		c <- time.Now()
		return c
	}
	authOpenBrowser = func(string) error {
		t.Error("the browser must not be opened with --no-browser")
		return nil
	}
	authHostname = func() (string, error) { return "test-box", nil }

	t.Cleanup(func() {
		server.Close()
		api.SetBaseURL(oldURL)
		api.SetAuthToken("", "")
		api.SetTarget("", "")
		authWait, authOpenBrowser, authHostname = oldWait, oldBrowser, oldHost
	})

	return fake
}

// login, then whoami, then a cloud call (db list) that must use the login
// over the KOOL_API_TOKEN a project .env set, then logout
func TestCloudLoginWhoamiLogoutEndToEnd(t *testing.T) {
	fake := withFakeCloudAPI(t)
	home := t.TempDir()
	env := testAuthEnv(t, home)
	env.Set("KOOL_API_TOKEN", testProjectToken)

	// login
	root, stdout, stderr, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "login", "--no-browser"})
	if err := root.Execute(); err != nil {
		t.Fatalf("login failed: %v (stderr: %s)", err, stderr)
	}

	// the link carries no code: the user types it (no pre-filled approval)
	if !strings.Contains(stderr.String(), "WDJB-MJHT") || !strings.Contains(stderr.String(), api.BaseURL()[:len(api.BaseURL())-4]+"/cli/login ") {
		t.Errorf("expected the code and the bare link on stderr; got %q", stderr)
	}
	if fake.startedWith != "test-box" {
		t.Errorf("expected the host name sent; got %q", fake.startedWith)
	}
	if fake.polls != 3 {
		t.Errorf("expected to keep polling through pending and slow_down; got %d polls", fake.polls)
	}
	if strings.Contains(stdout.String()+stderr.String(), testLoginToken) {
		t.Error("the token must never be printed")
	}

	stored, err := auth.Load(home, api.BaseURL())
	if err != nil || stored == nil || stored.Token != testLoginToken || stored.UserEmail != "dev@example.com" || stored.ExpiresAt == nil {
		t.Fatalf("expected the login stored; got %+v, %v", stored, err)
	}
	if info, _ := os.Stat(auth.Path(home)); info.Mode().Perm() != 0o600 {
		t.Errorf("expected the credentials at 0600; got %v", info.Mode().Perm())
	}

	// whoami
	root, stdout, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "whoami"})
	if err = root.Execute(); err != nil {
		t.Fatalf("whoami failed: %v", err)
	}
	for _, want := range []string{"dev@example.com", "kool cloud login", "user (All your teams)", "Acme (owner)", "12 (api)", "Client (member)"} {
		if !strings.Contains(stdout.String(), want) {
			t.Errorf("expected whoami to say %q; got:\n%s", want, stdout)
		}
	}

	// whoami --json: pure JSON on stdout, with the source
	root, stdout, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "whoami", "--json"})
	if err = root.Execute(); err != nil {
		t.Fatalf("whoami --json failed: %v", err)
	}
	var body map[string]any
	if err = json.Unmarshal(stdout.Bytes(), &body); err != nil {
		t.Fatalf("expected JSON on stdout; got %q: %v", stdout, err)
	}
	if body["source"] != "login" {
		t.Errorf("expected source login; got %v", body["source"])
	}

	// a cloud call: the login, not the project .env's KOOL_API_TOKEN, with
	// the disclosure on stderr and pure JSON on stdout
	root, _, stderr, dbOut := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "db", "list", "--json", "--team", "4"})
	if err = root.Execute(); err != nil {
		t.Fatalf("db list failed: %v", err)
	}
	if len(fake.dbListAuth) != 1 || fake.dbListAuth[0] != testLoginToken {
		t.Errorf("expected db list to authenticate with the login; got %v", fake.dbListAuth)
	}
	if fake.dbListTeam[0] != "4" {
		t.Errorf("expected --team sent as %s; got %v", api.TeamHeader, fake.dbListTeam)
	}
	if !strings.Contains(stderr.String(), "Acting as dev@example.com (kool cloud login) on team 4") || !strings.Contains(stderr.String(), "KOOL_API_TOKEN is set but not used") {
		t.Errorf("expected the disclosure on stderr; got %q", stderr)
	}
	var rows []map[string]any
	if err = json.Unmarshal(dbOut.Bytes(), &rows); err != nil || len(rows) != 1 {
		t.Errorf("expected pure JSON rows on stdout; got %q: %v", dbOut, err)
	}

	// --token still wins over the login
	root, _, stderr, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "db", "list", "--json", "--token", "explicit-token"})
	if err = root.Execute(); err != nil {
		t.Fatalf("db list --token failed: %v", err)
	}
	if fake.dbListAuth[1] != "explicit-token" || !strings.Contains(stderr.String(), "--token") {
		t.Errorf("expected --token to win; got %v (stderr %q)", fake.dbListAuth, stderr)
	}
	api.SetAuthToken("", "")
	env.Set("KOOL_API_TOKEN", testProjectToken)

	// logout: revokes and forgets
	root, _, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "logout"})
	if err = root.Execute(); err != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if len(fake.revoked) != 1 || fake.revoked[0] != testLoginToken {
		t.Errorf("expected the login revoked; got %v", fake.revoked)
	}
	if stored, _ = auth.Load(home, api.BaseURL()); stored != nil {
		t.Errorf("expected the login forgotten; got %+v", stored)
	}

	// after logout, KOOL_API_TOKEN is used again, as before
	root, _, stderr, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "db", "list", "--json"})
	if err = root.Execute(); err != nil {
		t.Fatalf("db list after logout failed: %v", err)
	}
	if last := fake.dbListAuth[len(fake.dbListAuth)-1]; last != testProjectToken {
		t.Errorf("expected KOOL_API_TOKEN after logout; got %q", last)
	}
	if !strings.Contains(stderr.String(), "Using the API token in KOOL_API_TOKEN") {
		t.Errorf("expected the env disclosure; got %q", stderr)
	}
}

func TestCloudLoginWithTokenReadsStdin(t *testing.T) {
	fake := withFakeCloudAPI(t)
	home := t.TempDir()
	env := testAuthEnv(t, home)

	oldStdin, oldTTY := authStdin, authStdinIsTTY
	authStdin = strings.NewReader(testLoginToken + "\n")
	authStdinIsTTY = func() bool { return false }
	t.Cleanup(func() { authStdin, authStdinIsTTY = oldStdin, oldTTY })

	// an API token that expires: logout still only forgets it
	fake.whoamiExpiresAt = `"` + time.Now().Add(30*24*time.Hour).UTC().Format(time.RFC3339) + `"`

	root, stdout, stderr, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "login", "--with-token"})
	if err := root.Execute(); err != nil {
		t.Fatalf("login --with-token failed: %v", err)
	}
	if out := stdout.String(); strings.Contains(out, "revokes") || !strings.Contains(out, "forgets it on this computer") {
		t.Errorf("expected a pasted token to be described as forgotten on logout, never revoked; got %q", out)
	}

	stored, _ := auth.Load(home, api.BaseURL())
	if stored == nil || stored.Token != testLoginToken || stored.Kind != "user" {
		t.Fatalf("expected the piped token stored; got %+v", stored)
	}
	if strings.Contains(stdout.String()+stderr.String(), testLoginToken) {
		t.Error("the token must never be printed")
	}

	if stored.Origin != auth.OriginPasted {
		t.Errorf("expected a pasted token marked as such; got %q", stored.Origin)
	}

	// logout forgets a pasted API token but never revokes it: it may be a
	// CI token
	root, stdout, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "logout"})
	if err := root.Execute(); err != nil {
		t.Fatalf("logout failed: %v", err)
	}
	if len(fake.revoked) != 0 {
		t.Errorf("a pasted token must never be revoked; revoked %v", fake.revoked)
	}
	if !strings.Contains(stdout.String(), "still valid") {
		t.Errorf("expected logout to say the API token is still valid; got %q", stdout)
	}
	authStdin = strings.NewReader(testLoginToken + "\n")
	root, _, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "login", "--with-token"})
	if err := root.Execute(); err != nil {
		t.Fatalf("login --with-token failed: %v", err)
	}

	// a token Kool.dev Cloud refuses is not stored
	authStdin = strings.NewReader("wrong-token\n")
	root, _, _, _ = newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "login", "--with-token"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "not accepted") {
		t.Errorf("expected a refused token to fail; got %v", err)
	}
	if stored, _ = auth.Load(home, api.BaseURL()); stored == nil || stored.Token != testLoginToken {
		t.Errorf("expected the previous login kept; got %+v", stored)
	}
}

func TestCloudExpiredLoginFallsBackToEnvAndSaysSo(t *testing.T) {
	withFakeCloudAPI(t)
	home := t.TempDir()
	past := time.Now().Add(-time.Hour)
	if err := auth.Save(home, auth.Credential{APIURL: api.BaseURL(), Token: testLoginToken, UserEmail: "dev@example.com", Kind: "user", ExpiresAt: &past}); err != nil {
		t.Fatal(err)
	}

	env := testAuthEnv(t, home)

	// no other token: a clear error
	root, _, _, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "db", "list"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "expired") || !strings.Contains(err.Error(), "kool cloud login") {
		t.Errorf("expected an expired-login error; got %v", err)
	}

	// with KOOL_API_TOKEN: used, and the expiry said
	env.Set("KOOL_API_TOKEN", testProjectToken)
	root, _, stderr, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "db", "list", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("db list failed: %v", err)
	}
	if !strings.Contains(stderr.String(), "expired") || !strings.Contains(stderr.String(), "KOOL_API_TOKEN") {
		t.Errorf("expected the expiry and the env token said; got %q", stderr)
	}
}

func TestCloudLogoutWithoutLogin(t *testing.T) {
	withFakeCloudAPI(t)
	env := testAuthEnv(t, t.TempDir())

	root, stdout, _, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "logout"})
	if err := root.Execute(); err != nil {
		t.Fatalf("logout without a login must not fail: %v", err)
	}
	if !strings.Contains(stdout.String(), "Not logged in") {
		t.Errorf("expected 'Not logged in'; got %q", stdout)
	}
}

func TestVerificationLinkOnlyOpensTheAPIHost(t *testing.T) {
	old := api.BaseURL()
	api.SetBaseURL("https://kool.dev/api")
	t.Cleanup(func() { api.SetBaseURL(old) })

	if link, err := verificationLink("https://kool.dev/cli/login"); err != nil || link != "https://kool.dev/cli/login" {
		t.Errorf("expected the panel's page accepted; got %q, %v", link, err)
	}
	for _, bad := range []string{"file:///etc/passwd", "https://evil.example/cli/login", "C:\\Windows\\calc.exe", "javascript:alert(1)", ""} {
		if _, err := verificationLink(bad); err == nil {
			t.Errorf("expected %q refused", bad)
		}
	}
}

func TestPrintableDropsTerminalEscapes(t *testing.T) {
	if got := printable("WDJB\x1b]52;c;evil\x07-MJHT\u202e"); got != "WDJB]52;c;evil-MJHT" {
		t.Errorf("unexpected %q", got)
	}
}

func TestDeviceIntervalDefaultsToFiveSeconds(t *testing.T) {
	if deviceInterval(0) != 5*time.Second || deviceInterval(-1) != 5*time.Second || deviceInterval(7) != 7*time.Second {
		t.Errorf("unexpected intervals: %v %v %v", deviceInterval(0), deviceInterval(-1), deviceInterval(7))
	}
}

func TestCloudLogoutJSONKeepsStdoutPure(t *testing.T) {
	withFakeCloudAPI(t)
	home := t.TempDir()
	env := testAuthEnv(t, home)
	env.Set("KOOL_API_TOKEN", testProjectToken)
	if err := auth.Save(home, auth.Credential{APIURL: api.BaseURL(), Token: testLoginToken, Origin: auth.OriginDevice, UserEmail: "dev@example.com"}); err != nil {
		t.Fatal(err)
	}

	root, out, _, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "logout", "--json"})
	if err := root.Execute(); err != nil {
		t.Fatalf("logout --json failed: %v", err)
	}

	var body map[string]any
	if err := json.Unmarshal(out.Bytes(), &body); err != nil || body["logged_out"] != true || body["revoked"] != true {
		t.Errorf("expected one JSON object on stdout; got %q (%v)", out, err)
	}
}

func TestVerificationLinkKeepsTheAPIScheme(t *testing.T) {
	old := api.BaseURL()
	api.SetBaseURL("https://kool.dev/api")
	t.Cleanup(func() { api.SetBaseURL(old) })

	if _, err := verificationLink("http://kool.dev/cli/login"); err == nil {
		t.Error("expected an http link refused for an https API")
	}
}

func TestSaveLoginRefusesAnApprovalWithoutToken(t *testing.T) {
	withFakeCloudAPI(t)
	home := t.TempDir()
	env := testAuthEnv(t, home)
	if err := auth.Save(home, auth.Credential{APIURL: api.BaseURL(), Token: testLoginToken, Origin: auth.OriginDevice}); err != nil {
		t.Fatal(err)
	}

	cloud := NewCloud()
	cloud.env = env
	if err := saveLogin(context.Background(), cloud, &api.LoginToken{}); err == nil {
		t.Error("expected an approval without a token refused")
	}
	if stored, _ := auth.Load(home, api.BaseURL()); stored == nil || stored.Token != testLoginToken {
		t.Errorf("expected the good login kept; got %+v", stored)
	}
}

func TestTransientPollErrors(t *testing.T) {
	for err, want := range map[error]bool{
		&api.ErrAPI{Status: 502}:       true,
		&api.ErrAPI{Status: 429}:       true,
		&api.ErrAPI{Status: 400}:       false,
		&api.ErrAPI{Status: 404}:       false,
		errors.New("connection reset"): true,
	} {
		if got := transientPollError(err); got != want {
			t.Errorf("transientPollError(%v) = %v; want %v", err, got, want)
		}
	}
}

// a poll that never answers ends the login when the code expires, instead
// of keeping it waiting
func TestCloudLoginStopsWaitingWhenTheCodeExpires(t *testing.T) {
	withFakeCloudAPI(t)
	env := testAuthEnv(t, t.TempDir())

	release := make(chan struct{})
	hanging := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		if r.URL.Path == "/api/auth/device" {
			_, _ = io.WriteString(w, `{"device_code":"kld_abc","user_code":"WDJB-MJHT","verification_uri":"http://`+r.Host+`/cli/login","expires_in":1,"interval":1}`)
			return
		}
		// the poll never answers
		_, _ = io.Copy(io.Discard, r.Body)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	t.Cleanup(hanging.Close)
	t.Cleanup(func() { close(release) })
	api.SetBaseURL(hanging.URL + "/api")

	root, _, _, _ := newTestAuthRoot(t, env)
	root.SetArgs([]string{"cloud", "login", "--no-browser"})

	done := make(chan error, 1)
	go func() { done <- root.Execute() }()

	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "expired") {
			t.Errorf("expected the login to end with the code expired; got %v", err)
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the login kept waiting on a poll after the code expired")
	}
}
