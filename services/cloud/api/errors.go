package api

import (
	"errors"
	"fmt"
	"net/http"
	"sort"
	"strings"
)

// CodeCLITooOld is the error code of Kool.dev Cloud refusing a kool CLI older
// than the version it requires (HTTP 426 Upgrade Required)
const CodeCLITooOld = "cli-too-old"

// MinCLIVersionHeader names the oldest kool CLI version Kool.dev Cloud
// accepts, on its HTTP 426 answer
const MinCLIVersionHeader = "x-kool-min-cli-version"

const (
	cliTooOldDocsURL = "https://kool.dev/errors/cli-too-old"
	cliTooOldHint    = "Upgrade the kool CLI: curl -fsSL https://kool.dev/install | bash (or your package manager), then run the command again."
)

// ErrBadAPIServer represents some issue in the API side
var ErrBadAPIServer error

// ErrMissingToken is the lack of the access token
var ErrMissingToken error

// ErrDeployFailed is returned when checking the status of a failed deploy
var ErrDeployFailed error

// ErrUnauthorized unauthorized; please check your KOOL_API_TOKEN
var ErrUnauthorized error

// failed validating deploy payload
var ErrPayloadValidation error

// ErrBadResponseStatus unexpected return status
var ErrBadResponseStatus error

// ErrUnexpectedResponse bad API response; please ask for support
var ErrUnexpectedResponse error

// ErrAPI reprents a default error returned from the API
type ErrAPI struct {
	Status int

	Message string                 `json:"message"`
	Errors  map[string]interface{} `json:"errors"`

	// Hint, Code and DocsURL explain a failure the API classified: what to
	// do, a stable error code and the page on how to fix it. Optional.
	Hint    string `json:"hint"`
	Code    string `json:"code"`
	DocsURL string `json:"docs_url"`

	// MinVersion is the oldest kool CLI version Kool.dev Cloud accepts,
	// sent when it refuses this one as too old (HTTP 426)
	MinVersion string `json:"min_version"`

	// CurrentVersion is the version of this CLI, set on a 426 answer
	CurrentVersion string `json:"-"`

	// Issues are the findings of the kool.cloud.yml validation, with file,
	// line and hint apart; only sent when the config was refused
	Issues []ConfigIssue `json:"issues"`

	// Ports are the ports a service listens on, sent when a tunnel to it
	// needs one picked
	Ports []any `json:"ports"`

	// Teams and Projects are the choices Kool.dev Cloud lists when a login
	// (user-level token) has to say which team or project it acts on
	Teams    []Choice `json:"teams"`
	Projects []Choice `json:"projects"`

	// UpgradeURL, Plan and NextPlan come with Kool Watch's plan limit
	// (HTTP 402, code plan_limit): where a person upgrades the plan, the
	// plan and the one that would make room. Site is the site already
	// watched, with code already_watched (HTTP 409).
	UpgradeURL string         `json:"upgrade_url"`
	Plan       *WatchPlan     `json:"plan"`
	NextPlan   *WatchNextPlan `json:"next_plan"`
	Site       *WatchSite     `json:"site"`

	// RawError, ErrorDescription and Interval are a device-flow answer
	// (RFC 8628); see OAuthError. Other answers send "error": true, so the
	// field takes any JSON value.
	RawError         any    `json:"error"`
	ErrorDescription string `json:"error_description"`
	Interval         int    `json:"interval"`
}

// OAuthError is the device-flow error code (authorization_pending,
// slow_down, access_denied, expired_token), or empty
func (e *ErrAPI) OAuthError() string {
	if s, ok := e.RawError.(string); ok {
		return s
	}
	return ""
}

// Choice is a team or a project Kool.dev Cloud offers to pick from
type Choice struct {
	ID     int64  `json:"id"`
	Name   string `json:"name"`
	TeamID int64  `json:"team_id,omitempty"`
	Team   string `json:"team,omitempty"`
}

// IsCLITooOld tells whether Kool.dev Cloud refused this CLI as too old
func (e *ErrAPI) IsCLITooOld() bool {
	return e.Status == http.StatusUpgradeRequired || e.Code == CodeCLITooOld
}

// ErrorFields are the API error's code, hint, docs page, HTTP status and, for
// a CLI too old, the versions: fields of their own in the --output json error
// object; empty ones are left out
func (e *ErrAPI) ErrorFields() map[string]any {
	fields := map[string]any{
		"code":     strings.TrimSpace(e.Code),
		"hint":     strings.TrimSpace(e.Hint),
		"docs_url": strings.TrimSpace(e.DocsURL),
	}

	if e.Status > 0 {
		fields["http_status"] = e.Status
	}

	if e.MinVersion != "" {
		fields["min_version"] = e.MinVersion
		fields["current_version"] = e.CurrentVersion
	}

	// where a person upgrades the Kool Watch plan, and to what
	if e.UpgradeURL != "" {
		fields["upgrade_url"] = e.UpgradeURL
	}
	if e.Plan != nil {
		fields["plan"] = e.Plan
	}
	if e.NextPlan != nil {
		fields["next_plan"] = e.NextPlan
	}

	// the teams or projects to pick from, when a login must say which
	if len(e.Teams) > 0 {
		fields["teams"] = e.Teams
	}
	if len(e.Projects) > 0 {
		fields["projects"] = e.Projects
	}

	return fields
}

// cliTooOld completes Kool.dev Cloud's 426 answer: the minimum version from
// the response header when the body has none, and the code, hint, docs page
// and message a panel may leave out
func (e *ErrAPI) cliTooOld(headerMinVersion, currentVersion string) {
	if strings.TrimSpace(e.MinVersion) == "" {
		e.MinVersion = strings.TrimSpace(headerMinVersion)
	}
	e.MinVersion = strings.TrimSpace(e.MinVersion)
	e.CurrentVersion = currentVersion

	if strings.TrimSpace(e.Code) == "" {
		e.Code = CodeCLITooOld
	}
	if strings.TrimSpace(e.Hint) == "" {
		e.Hint = cliTooOldHint
	}
	if strings.TrimSpace(e.DocsURL) == "" {
		e.DocsURL = cliTooOldDocsURL
	}
	if strings.TrimSpace(e.Message) == "" {
		e.Message = "this kool CLI is too old for Kool.dev Cloud"
	}
}

// ConfigErrors returns the kool.cloud.yml findings that refused the deploy
func (e *ErrAPI) ConfigErrors() (errs []ConfigIssue) {
	for _, issue := range e.Issues {
		if issue.IsError() {
			errs = append(errs, issue)
		}
	}

	return
}

// ConfigWarnings returns the kool.cloud.yml findings that are only warnings
func (e *ErrAPI) ConfigWarnings() (warnings []ConfigIssue) {
	for _, issue := range e.Issues {
		if !issue.IsError() {
			warnings = append(warnings, issue)
		}
	}

	return
}

// PlainMessage is the error without its terminal framing: no status line,
// and no hint, error code or docs page, which the JSON error object carries
// as fields of their own. Field and config errors follow the message, one
// per line.
func (e *ErrAPI) PlainMessage() string {
	msg := strings.TrimSpace(e.Message)

	if configErrors := e.ConfigErrors(); len(configErrors) > 0 {
		msg += "\n" + strings.TrimSpace(RenderConfigIssues(configErrors, "✗"))
	} else if len(e.Errors) > 0 {
		keys := make([]string, 0, len(e.Errors))
		for k := range e.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		for _, k := range keys {
			msg += fmt.Sprintf("\n%s > %v", k, firstMessage(e.Errors[k]))
		}
	}

	if msg == "" {
		return strings.TrimSpace(e.Error())
	}

	return strings.TrimSpace(msg)
}

// Error returns the string representation for the error
func (e *ErrAPI) Error() string {
	if configErrors := e.ConfigErrors(); len(configErrors) > 0 {
		msg := fmt.Sprintf("\n%d - %s\n\n%s\n", e.Status, e.Message, RenderConfigIssues(configErrors, "✗"))

		if warnings := e.ConfigWarnings(); len(warnings) > 0 {
			msg += fmt.Sprintf("\nWarnings:\n%s\n", RenderConfigIssues(warnings, "!"))
		}

		return msg
	}

	if len(e.Errors) > 0 {
		keys := make([]string, 0, len(e.Errors))
		for k := range e.Errors {
			keys = append(keys, k)
		}
		sort.Strings(keys)

		s := []string{}
		for _, k := range keys {
			s = append(s, fmt.Sprintf("\t%s > %v", k, firstMessage(e.Errors[k])))
		}
		return fmt.Sprintf("\n%d - %s\n\n%s\n", e.Status, e.Message, strings.Join(s, "\n")) + e.classification()
	}

	return fmt.Sprintf("\n%d - %s\n", e.Status, e.Message) + e.classification()
}

// classification is the hint, error code and docs page of a classified
// failure, one per line; empty for an error the API did not classify
func (e *ErrAPI) classification() string {
	var extra strings.Builder

	if e.MinVersion != "" {
		current := e.CurrentVersion
		if current == "" {
			current = "unknown"
		}
		fmt.Fprintf(&extra, "Kool.dev Cloud needs kool CLI %s or later (this is %s).\n", e.MinVersion, current)
	}

	if hint := strings.TrimSpace(e.Hint); hint != "" {
		fmt.Fprintf(&extra, "Hint: %s\n", hint)
	}

	if code := strings.TrimSpace(e.Code); code != "" {
		fmt.Fprintf(&extra, "Error code: %s", code)
		if docs := strings.TrimSpace(e.DocsURL); docs != "" {
			fmt.Fprintf(&extra, " (how to fix it: %s)", docs)
		}
		extra.WriteString("\n")
	}

	return extra.String()
}

// firstMessage is the first message of a validation error entry, which is
// a list of messages in Laravel's shape but may be anything
func firstMessage(v interface{}) interface{} {
	if list, isList := v.([]interface{}); isList {
		if len(list) == 0 {
			return ""
		}
		return list[0]
	}

	return v
}

func init() {
	ErrBadAPIServer = errors.New("bad API server response")
	ErrDeployFailed = errors.New("deploy process has failed")
	ErrUnauthorized = errors.New("unauthorized; please check your KOOL_API_TOKEN")
	ErrPayloadValidation = errors.New("failed validating deploy payload")
	ErrBadResponseStatus = errors.New("unexpected return status")
	ErrUnexpectedResponse = errors.New("bad API response; please ask for support")
	ErrMissingToken = errors.New("missing KOOL_API_TOKEN")
}
