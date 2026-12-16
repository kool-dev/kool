package api

import (
	"net/http"
	"strings"
)

var (
	apiBaseURL string = "https://kool.dev/api"

	cliVersion string

	// authToken is the token of the command's `kool cloud login`, when it
	// is the one in use; kept here rather than in KOOL_API_TOKEN so it is
	// never passed on to the processes kool starts. authTokenURL is the API
	// it was issued for: it is never sent anywhere else.
	authToken, authTokenURL string

	// targetTeam and targetProject say which team and project a login
	// (user-level token) acts on: --team and --project
	targetTeam, targetProject string
)

// TeamHeader and ProjectHeader name the team and the project a request made
// with a login acts on. Kool.dev Cloud ignores them for team, project and
// environment tokens, which name their own.
const (
	TeamHeader    = "X-Kool-Team"
	ProjectHeader = "X-Kool-Project"
)

// SetAuthToken makes every call to apiURL authenticate with token (a
// login's), over KOOL_API_TOKEN; empty goes back to KOOL_API_TOKEN. Calls
// to any other URL never carry it.
func SetAuthToken(token, apiURL string) {
	authToken, authTokenURL = token, normalizeURL(apiURL)
}

// loginTokenFor returns the login token when the calls go to the API it was
// issued for
func loginTokenFor(baseURL string) string {
	if authToken == "" || authTokenURL == "" || normalizeURL(baseURL) != authTokenURL {
		return ""
	}
	return authToken
}

func normalizeURL(u string) string {
	return strings.TrimRight(strings.TrimSpace(u), "/")
}

// SetTarget sets the team and project sent with every call; empty values
// are not sent
func SetTarget(team, project string) {
	targetTeam, targetProject = strings.TrimSpace(team), strings.TrimSpace(project)
}

// Target returns the team and project sent with every call
func Target() (team, project string) {
	return targetTeam, targetProject
}

func addTargetHeaders(request *http.Request) {
	if targetTeam != "" {
		request.Header.Set(TeamHeader, targetTeam)
	}
	if targetProject != "" {
		request.Header.Set(ProjectHeader, targetProject)
	}
}

// SetBaseURL defines the target Kool API URL to be used
// when reaching out endpoints.
func SetBaseURL(url string) {
	apiBaseURL = url
}

// SetCliVersion injects version to this package
func SetCliVersion(v string) {
	cliVersion = v
}

// BaseURL is the Kool API URL endpoints are called on
func BaseURL() string {
	return apiBaseURL
}
