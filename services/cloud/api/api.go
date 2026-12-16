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
	// never passed on to the processes kool starts
	authToken string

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

// SetAuthToken makes every call authenticate with token (a login's), over
// KOOL_API_TOKEN; empty goes back to KOOL_API_TOKEN
func SetAuthToken(token string) {
	authToken = token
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
