package commands

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/auth"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"runtime"
	"strings"
	"time"
	"unicode"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

// Commands of kool cloud that handle the login themselves: they need no
// token resolved before they run (whoami does, but says who it is itself)
var cloudAuthCommands = map[string]bool{"login": true, "logout": true, "whoami": true}

// revokeTimeout bounds a revocation, so logout never hangs on a panel
// that cannot be reached
const revokeTimeout = 10 * time.Second

// variables so tests can fake time, the browser, stdin and the host name
var (
	authNow                    = time.Now
	authWait                   = time.After
	authOpenBrowser            = openBrowser
	authHostname               = os.Hostname
	authStdin        io.Reader = os.Stdin
	authStdinIsTTY             = func() bool { return term.IsTerminal(int(os.Stdin.Fd())) }
	authReadPassword           = func() ([]byte, error) { return term.ReadPassword(int(os.Stdin.Fd())) }
	authPromptSelect           = shell.NewPromptSelect
)

// isCloudAuthCommand tells whether cmd is kool cloud login, logout or whoami
func isCloudAuthCommand(cmd *cobra.Command) bool {
	return cmd.Parent() != nil && cmd.Parent().Name() == "cloud" && cloudAuthCommands[cmd.Name()]
}

// cloudAuth is the token a cloud command uses and where it came from
type cloudAuth struct {
	source       auth.Source
	login        *auth.Credential
	loginExpired bool
	candidates   auth.Candidates
	// target is what a login acts on, as the disclosure says it: the
	// domain, team and project, each marked when a .env file set it
	target string
}

// home is the user's home directory, where the login is stored
func authHome(env environment.EnvStorage) string {
	if home := env.Get("HOME"); home != "" {
		return home
	}
	if runtime.GOOS == "windows" {
		return env.Get("USERPROFILE")
	}
	return ""
}

// resolveCloudAuth picks the token of a cloud command (auth.Precedence: an
// explicit --token, then the login, then KOOL_API_TOKEN) and points the API
// client at it. An expired login is skipped, and said so.
func resolveCloudAuth(env environment.EnvStorage, flagToken string) (a cloudAuth, warning string) {
	login, err := auth.Load(authHome(env), api.BaseURL())
	if err != nil {
		warning = fmt.Sprintf("Ignoring your kool cloud login: %v", err)
	}

	a.login = login
	a.candidates = auth.Candidates{Flag: flagToken, Env: env.Get("KOOL_API_TOKEN")}

	if login != nil {
		if login.Expired(authNow()) {
			a.loginExpired = true
		} else {
			a.candidates.Login = login.Token
		}
	}

	var token string
	token, a.source = auth.Resolve(a.candidates)

	switch a.source {
	case auth.SourceLogin:
		// only ever sent to the API the login was made on
		api.SetAuthToken(token, login.APIURL)
	case auth.SourceFlag:
		// as before: --token is shared with the rest of kool as KOOL_API_TOKEN
		env.Set("KOOL_API_TOKEN", token)
		api.SetAuthToken("", "")
	default:
		api.SetAuthToken("", "")
	}

	return
}

// missingTokenError explains that no token is available
func (a cloudAuth) missingTokenError() error {
	if a.loginExpired {
		return fmt.Errorf("your kool cloud login (%s) expired on %s - run kool cloud login again, or set the KOOL_API_TOKEN environment variable", a.login.Who(), a.login.ExpiresAt.Local().Format("2006-01-02"))
	}

	return fmt.Errorf("missing Kool.dev Cloud API token - run kool cloud login, or set the KOOL_API_TOKEN environment variable (preferred over --token, whose value shows up in the process list)")
}

// notice is the one line, on stderr, that says whose authority a command
// acts under
func (a cloudAuth) notice() string {
	var expired string
	if a.loginExpired {
		expired = fmt.Sprintf("Your kool cloud login expired on %s (run kool cloud login again). ", a.login.ExpiresAt.Local().Format("2006-01-02"))
	}

	switch a.source {
	case auth.SourceLogin:
		msg := fmt.Sprintf("Acting as %s (kool cloud login)", printable(a.login.Who()))
		if a.target != "" {
			msg += " on " + a.target
		}
		if a.candidates.Env != "" {
			msg += "; KOOL_API_TOKEN is set but not used (pass --token to use another token)"
		}
		return msg
	case auth.SourceFlag:
		return expired + "Using the API token from --token"
	case auth.SourceEnv:
		return expired + "Using the API token in KOOL_API_TOKEN"
	}

	return ""
}

// applyCloudTarget sends --team and --project (or KOOL_CLOUD_TEAM and
// KOOL_CLOUD_PROJECT) with every call: where a login acts. It returns how
// the disclosure line describes it: a login reaches every team of its user,
// so values a cloned repository's .env chose are pointed out.
func applyCloudTarget(env environment.EnvStorage, team, project string) (described string) {
	var parts []string

	describe := func(label, flagValue, envKey string) string {
		value := flagValue
		if value == "" {
			value = env.Get(envKey)
		}
		if value == "" {
			return ""
		}
		part := fmt.Sprintf("%s %s", label, printable(value))
		if flagValue == "" && envFromFile(envKey) {
			part += " (from .env)"
		}
		parts = append(parts, part)
		return value
	}

	describe("domain", "", "KOOL_DEPLOY_DOMAIN")
	team = describe("team", team, "KOOL_CLOUD_TEAM")
	project = describe("project", project, "KOOL_CLOUD_PROJECT")

	api.SetTarget(team, project)

	return strings.Join(parts, ", ")
}

// NewCloudLoginCommand initializes the kool cloud login command
func NewCloudLoginCommand(cloud *Cloud) *cobra.Command {
	var noBrowser, withToken bool

	cmd := &cobra.Command{
		Use:   "login",
		Short: "Log in as yourself, across all your teams",
		Long: `Logs the kool CLI in to Kool.dev Cloud as you. The login acts as your user,
in every team you belong to, with what you may do there: deploy, run commands,
read logs and database credentials. It is stored in ~/.kool/credentials.json
(readable by you only), lasts 90 days, shows up on the API tokens page of your
account as "kool CLI login on <this computer>", and can be revoked there or with
kool cloud logout.

kool cloud login shows a one-time code and opens Kool.dev in your browser, where
you approve it. On a server or over SSH, pass --no-browser and open the link
on any device where you are logged in to Kool.dev.

On a computer without a browser at hand, you can also pipe an API token:
kool cloud login --with-token reads it from stdin, never from the command line.
CI should not log in: give it an API token in KOOL_API_TOKEN. A login stored on
a shared runner would be used by every later job instead of its own token.

Which token a kool cloud command uses: --token, when given; otherwise your
login; otherwise the KOOL_API_TOKEN environment variable. So a project .env
that sets KOOL_API_TOKEN does not override your login on your machine, and CI
without a login keeps using KOOL_API_TOKEN. Each command says on stderr whose
authority it acts under.

With a login, a command finds the team from the environment's domain or the
database it names. To create a new environment, say which project it belongs to
with --project (or KOOL_CLOUD_PROJECT); when a request needs a team, --team (or
KOOL_CLOUD_TEAM).`,
		Example: `  kool cloud login
  kool cloud login --no-browser
  echo "$KOOL_TOKEN" | kool cloud login --with-token`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			if withToken {
				// no interrupt handler here: Ctrl-C must still end a read
				// waiting on stdin
				return cloudLoginWithToken(context.Background(), cloud)
			}

			// Ctrl-C ends the polling cleanly
			ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
			defer stop()

			return cloudLoginDevice(ctx, cloud, noBrowser)
		},

		DisableFlagsInUseLine: true,
	}

	cmd.Flags().BoolVar(&noBrowser, "no-browser", false, "Do not open a browser: print the link and the code to open on any device")
	cmd.Flags().BoolVar(&withToken, "with-token", false, "Read an API token from stdin and store it as your login, instead of the browser flow (CI should use KOOL_API_TOKEN instead)")

	return cmd
}

// cloudLoginDevice runs the device flow: a code to approve in the browser
func cloudLoginDevice(ctx context.Context, cloud *Cloud, noBrowser bool) (err error) {
	var (
		client   = api.NewAuth()
		sh       = cloud.Shell()
		stderr   = sh.ErrStream()
		hostname = loginHostname()
		start    *api.DeviceLogin
	)

	if start, err = client.StartLogin(ctx, hostname); err != nil {
		return loginUnsupported(err)
	}

	link, linkErr := verificationLink(start.VerificationURI)
	if linkErr != nil {
		return linkErr
	}

	_, _ = fmt.Fprintf(stderr, "First copy your one-time code: %s\n", printable(start.UserCode))

	opened := false
	if !noBrowser && canOpenBrowser(cloud.env) {
		_, _ = fmt.Fprintf(stderr, "Opening %s in your browser: enter the code there, and approve.\n", link)
		opened = authOpenBrowser(link) == nil
	}
	if !opened {
		_, _ = fmt.Fprintf(stderr, "Open %s in a browser where you are logged in to Kool.dev, enter the code, and approve.\n", link)
	}
	_, _ = fmt.Fprintln(stderr, "Waiting for the approval...")

	var (
		interval = deviceInterval(start.Interval)
		deadline = authNow().Add(deviceLifetime(start.ExpiresIn))
		token    *api.LoginToken
		code     string
		next     int
	)

	// the code's lifetime bounds the polls too: a request that never
	// answers must not keep the login waiting after the code expired
	pollCtx, cancelPolls := context.WithTimeout(ctx, deviceLifetime(start.ExpiresIn))
	defer cancelPolls()

	expired := errors.New("the code expired before it was approved - run kool cloud login again")

	for {
		select {
		case <-pollCtx.Done():
			if ctx.Err() != nil {
				return errors.New("login cancelled")
			}
			return expired
		case <-authWait(interval):
		}

		if authNow().After(deadline) {
			return expired
		}

		if token, code, next, err = client.PollLogin(pollCtx, start.DeviceCode); err != nil {
			if ctx.Err() == nil && pollCtx.Err() != nil {
				return expired
			}
			// a network hiccup, a 5xx or a 429 is retried until the code
			// expires; anything else ends the login
			if ctx.Err() == nil && transientPollError(err) {
				continue
			}
			return err
		}

		switch code {
		case "":
			return saveLogin(ctx, cloud, token)
		case api.DeviceAuthorizationPending:
			continue
		case api.DeviceSlowDown:
			// RFC 8628 section 3.5: 5 seconds more, or what the server
			// asks for if that is longer
			interval = max(interval+5*time.Second, time.Duration(next)*time.Second)
		case api.DeviceAccessDenied:
			return errors.New("the login was denied in the browser")
		case api.DeviceExpiredToken:
			return errors.New("the code expired or was already used - run kool cloud login again")
		default:
			return fmt.Errorf("unexpected answer from Kool.dev Cloud: %s", printable(code))
		}
	}
}

// saveLogin stores the token an approved login received, replacing (and
// revoking) the login stored before
func saveLogin(ctx context.Context, cloud *Cloud, token *api.LoginToken) error {
	// an approval without a token is no login: never replace (and revoke)
	// a good one with it
	if token == nil || strings.TrimSpace(token.AccessToken) == "" {
		return errors.New("the login was approved but no token came back - run kool cloud login again")
	}

	credential := auth.Credential{
		APIURL:    api.BaseURL(),
		Token:     token.AccessToken,
		TokenID:   token.TokenID,
		TokenName: token.TokenName,
		Kind:      "user",
		Origin:    auth.OriginDevice,
		UserName:  token.User.Name,
		UserEmail: token.User.Email,
		CreatedAt: authNow().UTC(),
	}

	if expires, err := time.Parse(time.RFC3339, token.ExpiresAt); err == nil {
		credential.ExpiresAt = &expires
	}

	return storeLogin(ctx, cloud, credential)
}

func storeLogin(ctx context.Context, cloud *Cloud, credential auth.Credential) error {
	home := authHome(cloud.env)
	previous, _ := auth.Load(home, api.BaseURL())

	if err := auth.Save(home, credential); err != nil {
		return fmt.Errorf("could not store the login: %v", err)
	}

	// The login replaced is revoked, best effort: one login per computer.
	// Never a pasted API token.
	if previous != nil && previous.Token != credential.Token && previous.Revocable() {
		revokeCtx, cancel := context.WithTimeout(ctx, revokeTimeout)
		_ = api.NewAuth().RevokeLogin(revokeCtx, previous.Token)
		cancel()
	}

	sh := cloud.Shell()
	if sh.IsJSONOutput() {
		return printJSONResult(sh, map[string]any{
			"user":       map[string]string{"name": credential.UserName, "email": credential.UserEmail},
			"kind":       credential.Kind,
			"token_name": credential.TokenName,
			"expires_at": formatExpiry(credential.ExpiresAt, time.RFC3339),
			"api_url":    api.BaseURL(),
		})
	}

	who := printable(credential.Who())
	if credential.UserName != "" && credential.UserEmail != "" {
		who = printable(fmt.Sprintf("%s <%s>", credential.UserName, credential.UserEmail))
	}
	sh.Success(fmt.Sprintf("Logged in as %s.", who))

	// logout revokes only a login the browser flow minted; a pasted API
	// token is only forgotten on this computer
	logout := "kool cloud logout forgets it on this computer"
	if credential.Revocable() {
		logout = "kool cloud logout revokes it"
	}
	if credential.ExpiresAt != nil {
		sh.Println(fmt.Sprintf("The login lasts until %s; %s.", credential.ExpiresAt.Local().Format("2006-01-02"), logout))
	} else {
		sh.Println(fmt.Sprintf("The login does not expire; %s.", logout))
	}
	if cloud.env.Get("KOOL_API_TOKEN") != "" {
		sh.Println("It is used instead of KOOL_API_TOKEN; pass --token to use another token for one command.")
	}

	return nil
}

// cloudLoginWithToken stores an API token read from stdin as the login,
// after checking with Kool.dev Cloud whose it is
func cloudLoginWithToken(ctx context.Context, cloud *Cloud) (err error) {
	if cloud.env.Get("CI") != "" {
		cloud.Shell().Warning("CI is set: a stored login overrides KOOL_API_TOKEN for every later kool cloud command on this machine, other jobs' included. In CI, prefer KOOL_API_TOKEN without logging in.")
	}

	var token string
	if token, err = readTokenFromStdin(cloud.Shell().ErrStream()); err != nil {
		return
	}

	who, _, err := api.NewAuth().WhoAmI(ctx, token)
	if err != nil {
		var apiErr *api.ErrAPI
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			return errors.New("this token is not accepted by Kool.dev Cloud (wrong, expired or revoked)")
		}
		return loginUnsupported(err)
	}

	credential := auth.Credential{
		APIURL:    api.BaseURL(),
		Token:     token,
		Origin:    auth.OriginPasted,
		UserName:  who.User.Name,
		UserEmail: who.User.Email,
		CreatedAt: authNow().UTC(),
	}

	if who.Token != nil {
		credential.TokenID = who.Token.ID
		credential.TokenName = who.Token.Name
		credential.Kind = who.Token.Kind
		if who.Token.ExpiresAt != nil {
			if expires, perr := time.Parse(time.RFC3339, *who.Token.ExpiresAt); perr == nil {
				credential.ExpiresAt = &expires
			}
		}
	}

	return storeLogin(ctx, cloud, credential)
}

// readTokenFromStdin reads a token piped in, or typed without echo on a
// terminal: never from the command line, where ps and the shell history
// would keep it
func readTokenFromStdin(prompt io.Writer) (string, error) {
	var raw []byte

	if authStdinIsTTY() {
		_, _ = fmt.Fprint(prompt, "Paste your Kool.dev API token (input hidden): ")
		line, err := authReadPassword()
		_, _ = fmt.Fprintln(prompt)
		if err != nil {
			return "", err
		}
		raw = line
	} else {
		line, err := bufio.NewReader(io.LimitReader(authStdin, 4096)).ReadString('\n')
		if err != nil && err != io.EOF {
			return "", err
		}
		raw = []byte(line)
	}

	token := strings.TrimSpace(string(raw))
	if token == "" {
		return "", errors.New("no token on stdin - pipe one in: echo \"$TOKEN\" | kool cloud login --with-token")
	}

	return token, nil
}

// loginUnsupported explains an older Kool.dev Cloud without the login API
func loginUnsupported(err error) error {
	var apiErr *api.ErrAPI
	if errors.As(err, &apiErr) && (apiErr.Status == http.StatusNotFound || apiErr.Status == http.StatusMethodNotAllowed) {
		return fmt.Errorf("%s does not support kool cloud login yet - use an API token in KOOL_API_TOKEN", api.BaseURL())
	}

	return err
}

// NewCloudLogoutCommand initializes the kool cloud logout command
func NewCloudLogoutCommand(cloud *Cloud) *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Revoke your login on this computer",
		Long: `Revokes the token of your kool cloud login on Kool.dev Cloud, and deletes it
from ~/.kool/credentials.json. KOOL_API_TOKEN and --token are not affected.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cloudLogout(cloud)
		},

		DisableFlagsInUseLine: true,
	}
}

func cloudLogout(cloud *Cloud) (err error) {
	var (
		sh    = cloud.Shell()
		home  = authHome(cloud.env)
		login *auth.Credential
	)

	if login, err = auth.Load(home, api.BaseURL()); err != nil {
		return
	}

	if login == nil {
		if sh.IsJSONOutput() {
			return printJSONResult(sh, map[string]any{"logged_out": false, "revoked": false, "api_url": api.BaseURL()})
		}
		sh.Println(fmt.Sprintf("Not logged in to %s.", api.BaseURL()))
		return nil
	}

	// Forget it here first, so an unreachable panel or a Ctrl-C never
	// leaves it behind
	if err = auth.Delete(home, api.BaseURL()); err != nil {
		return
	}

	// Revoke only a login the browser flow minted: a pasted API token (a
	// CI token, say) is never revoked by kool
	var revokeErr error
	if login.Revocable() {
		ctx, cancel := context.WithTimeout(context.Background(), revokeTimeout)
		revokeErr = api.NewAuth().RevokeLogin(ctx, login.Token)
		cancel()
	}

	var apiErr *api.ErrAPI
	if revokeErr != nil && errors.As(revokeErr, &apiErr) && (apiErr.Status == http.StatusUnauthorized || apiErr.Code == "not_a_login_token") {
		// already revoked or expired: nothing left to revoke
		revokeErr = nil
	}

	if revokeErr != nil {
		name := login.TokenName
		if name == "" {
			name = "the kool CLI login"
		}
		sh.Warning(fmt.Sprintf("Forgot the login on this computer, but could not revoke it on Kool.dev Cloud (%v): revoke \"%s\" on the API tokens page of your account.", strings.TrimSpace(revokeErr.Error()), printable(name)))
	} else if !sh.IsJSONOutput() {
		sh.Success(fmt.Sprintf("Logged out %s.", printable(login.Who())))
	}

	if !login.Revocable() {
		progress(sh, "The API token itself is still valid: revoke it on the API tokens page if you no longer need it.")
	}
	if cloud.env.Get("KOOL_API_TOKEN") != "" {
		progress(sh, "KOOL_API_TOKEN is still set: kool cloud commands use it.")
	}

	if sh.IsJSONOutput() {
		return printJSONResult(sh, map[string]any{
			"logged_out": true,
			"revoked":    login.Revocable() && revokeErr == nil,
			"user":       login.UserEmail,
			"api_url":    api.BaseURL(),
		})
	}

	return nil
}

// NewCloudWhoamiCommand initializes the kool cloud whoami command
func NewCloudWhoamiCommand(cloud *Cloud) *cobra.Command {
	return &cobra.Command{
		Use:   "whoami",
		Short: "Show who kool cloud acts as, and how",
		Long: `Shows who kool cloud commands act as: your name and email, where the token
comes from (--token, your kool cloud login, or KOOL_API_TOKEN), its kind and
scope (a login reaches every team you belong to; an API token one team, project
or environment), its permissions, the teams and projects it reaches, and when
it expires.

With --json, the answer of Kool.dev Cloud is printed on stdout, with the token
source added.`,
		Example: `  kool cloud whoami
  kool cloud whoami --json`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			return cloudWhoami(cloud)
		},

		DisableFlagsInUseLine: true,
	}
}

var sourceLabels = map[auth.Source]string{
	auth.SourceFlag:  "--token",
	auth.SourceLogin: "kool cloud login",
	auth.SourceEnv:   "KOOL_API_TOKEN",
}

func cloudWhoami(cloud *Cloud) (err error) {
	sh := cloud.Shell()

	who, raw, err := api.NewAuth().WhoAmI(context.Background(), "")
	if err != nil {
		var apiErr *api.ErrAPI
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			if cloud.auth.source == auth.SourceLogin {
				return errors.New("your kool cloud login is no longer valid (revoked or expired) - run kool cloud login again")
			}
			return fmt.Errorf("the token from %s is not accepted by Kool.dev Cloud (wrong, expired or revoked)", sourceLabels[cloud.auth.source])
		}
		return loginUnsupported(err)
	}

	if sh.IsJSONOutput() {
		var body map[string]any
		if err = json.Unmarshal(raw, &body); err != nil {
			return err
		}
		body["source"] = string(cloud.auth.source)
		body["api_url"] = api.BaseURL()
		return printJSONResult(sh, body)
	}

	out := sh.OutStream()
	name := printable(who.User.Email)
	if who.User.Name != "" {
		name = printable(fmt.Sprintf("%s <%s>", who.User.Name, who.User.Email))
	}
	_, _ = fmt.Fprintf(out, "Acting as:   %s\n", name)
	_, _ = fmt.Fprintf(out, "Token from:  %s\n", sourceLabels[cloud.auth.source])

	if who.Token != nil {
		_, _ = fmt.Fprintf(out, "Token:       %s\n", printable(who.Token.Name))
		_, _ = fmt.Fprintf(out, "Kind:        %s (%s)\n", printable(who.Token.Kind), printable(who.Token.Scope))
		_, _ = fmt.Fprintf(out, "Permissions: %s\n", printable(strings.ReplaceAll(strings.Join(who.Token.Permissions, ", "), "*", "all")))

		expiry := "never"
		if who.Token.ExpiresAt != nil {
			if t, perr := time.Parse(time.RFC3339, *who.Token.ExpiresAt); perr == nil {
				expiry = fmt.Sprintf("%s (in %d days)", t.Local().Format("2006-01-02"), int(time.Until(t).Hours()/24))
			}
		}
		_, _ = fmt.Fprintf(out, "Expires:     %s\n", expiry)
	}

	if len(who.Teams) == 0 {
		_, _ = fmt.Fprintln(out, "Teams:       none")
		return nil
	}

	_, _ = fmt.Fprintln(out, "Teams:")
	for _, team := range who.Teams {
		projects := make([]string, 0, len(team.Projects))
		for _, p := range team.Projects {
			projects = append(projects, fmt.Sprintf("%d (%s)", p.ID, printable(p.Name)))
		}
		line := fmt.Sprintf("  %d  %s (%s)", team.ID, printable(team.Name), printable(team.Role))
		if len(projects) > 0 {
			line += "  projects: " + strings.Join(projects, ", ")
		}
		_, _ = fmt.Fprintln(out, line)
	}

	return nil
}

// pickLoginTarget lets a person pick the project (or team) Kool.dev Cloud
// asked a login for, and sends it from then on. False when there is nothing
// to pick or nobody to ask (not a terminal, --json): the error stands.
func pickLoginTarget(sh shell.Shell, err error, beforeAsk func()) (picked bool, perr error) {
	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || sh.IsJSONOutput() || !sh.IsTerminal() {
		return false, nil
	}

	var (
		choices  []api.Choice
		question string
		project  = apiErr.Code == "project_required"
	)

	switch apiErr.Code {
	case "project_required":
		choices, question = apiErr.Projects, "Which project does the new environment belong to?"
	case "team_required":
		choices, question = apiErr.Teams, "Which team?"
	default:
		return false, nil
	}

	if len(choices) == 0 {
		return false, nil
	}

	options := make([]string, len(choices))
	for i, c := range choices {
		options[i] = fmt.Sprintf("%d - %s", c.ID, printable(c.Name))
		if c.Team != "" {
			options[i] += fmt.Sprintf(" (team %s)", printable(c.Team))
		}
	}

	// whatever is drawing on the terminal stops before the question
	if beforeAsk != nil {
		beforeAsk()
	}

	answer, perr := authPromptSelect().Ask(question, options)
	if perr != nil {
		return false, perr
	}

	for i, option := range options {
		if option != answer {
			continue
		}
		team, proj := api.Target()
		if project {
			proj = fmt.Sprint(choices[i].ID)
		} else {
			team = fmt.Sprint(choices[i].ID)
		}
		api.SetTarget(team, proj)
		_, _ = fmt.Fprintf(sh.ErrStream(), "Next time, skip this question with %s.\n", targetHint(project, choices[i].ID))
		return true, nil
	}

	return false, nil
}

func targetHint(project bool, id int64) string {
	if project {
		return fmt.Sprintf("--project %d (or KOOL_CLOUD_PROJECT=%d in your .env)", id, id)
	}
	return fmt.Sprintf("--team %d (or KOOL_CLOUD_TEAM=%d)", id, id)
}

// transientPollError tells whether a failed poll is worth retrying: no
// answer at all, a server error, or a rate limit
func transientPollError(err error) bool {
	var apiErr *api.ErrAPI
	if errors.As(err, &apiErr) {
		return apiErr.Status >= 500 || apiErr.Status == http.StatusTooManyRequests
	}
	return true
}

// deviceInterval is how long to wait between polls: what the server said,
// or the 5 seconds RFC 8628 (section 3.2) says when it says nothing
func deviceInterval(interval int) time.Duration {
	if interval <= 0 {
		interval = 5
	}
	return time.Duration(interval) * time.Second
}

// deviceLifetime is how long to poll: what the server said, or the 10
// minutes it uses when it says nothing
func deviceLifetime(expiresIn int) time.Duration {
	if expiresIn <= 0 {
		expiresIn = 600
	}
	return time.Duration(expiresIn) * time.Second
}

// verificationLink checks the page the server asks the user to open: an
// http(s) URL on the host of the API kool talks to, never a file or another
// site, since it is opened in a browser
func verificationLink(raw string) (string, error) {
	link, err := url.Parse(strings.TrimSpace(raw))
	base, baseErr := url.Parse(api.BaseURL())

	if err != nil || baseErr != nil || (link.Scheme != "https" && link.Scheme != "http") || link.Host == "" ||
		!strings.EqualFold(link.Host, base.Host) || !strings.EqualFold(link.Scheme, base.Scheme) {
		return "", fmt.Errorf("unexpected login page from Kool.dev Cloud (%q); not opening it", printable(raw))
	}

	return link.String(), nil
}

// printable drops control characters (terminal escapes) from text the
// server sent, before printing it
func printable(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.In(r, unicode.Cf) {
			return -1
		}
		return r
	}, s)
}

// loginHostname names this computer in the login's token name
func loginHostname() string {
	name, err := authHostname()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(name)
}

// canOpenBrowser tells whether a browser can be opened here: not over SSH,
// and with a display on Linux
func canOpenBrowser(env environment.EnvStorage) bool {
	if env.Get("SSH_CONNECTION") != "" || env.Get("SSH_TTY") != "" {
		return false
	}
	if runtime.GOOS == "linux" && env.Get("DISPLAY") == "" && env.Get("WAYLAND_DISPLAY") == "" {
		return false
	}
	return true
}

func openBrowser(url string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	return cmd.Start()
}

func formatExpiry(t *time.Time, layout string) any {
	if t == nil {
		return nil
	}
	return t.UTC().Format(layout)
}
