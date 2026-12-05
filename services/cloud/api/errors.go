package api

import (
	"errors"
	"fmt"
	"sort"
	"strings"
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

	// Issues are the findings of the kool.cloud.yml validation, with file,
	// line and hint apart; only sent when the config was refused
	Issues []ConfigIssue `json:"issues"`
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
			s = append(s, fmt.Sprintf("\t%s > %s", k, firstMessage(e.Errors[k])))
		}
		return fmt.Sprintf("\n%d - %s\n\n%s\n", e.Status, e.Message, strings.Join(s, "\n"))
	}
	return fmt.Sprintf("\n%d - %s\n", e.Status, e.Message)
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
