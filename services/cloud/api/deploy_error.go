package api

import (
	"fmt"
	"unicode/utf8"
)

// Longest step and service deploy/error takes, in characters: a longer one
// would get the whole report refused, so they are cut to fit
const (
	deployErrorMaxStep    = 32
	deployErrorMaxService = 100
)

// DeployError consumes the API endpoint to inform a build error for a deployment
type DeployError struct {
	Endpoint
}

// DeployErrorResponse holds what the panel answers to a build error report.
// Code and DocsURL name the kind of failure and the page explaining how to
// fix it; a panel that does not classify failures leaves them empty.
type DeployErrorResponse struct {
	ID      int    `json:"id"`
	Status  string `json:"status"`
	Code    string `json:"code"`
	DocsURL string `json:"docs_url"`
}

// NewDeployError creates a new DeployError instance
func NewDeployError(created *DeployCreateResponse, err error) (c *DeployError) {
	c = &DeployError{
		Endpoint: NewDefaultEndpoint("POST"),
	}

	c.SetPath("deploy/error")
	c.Body().Set("id", fmt.Sprintf("%d", created.Deploy.ID))
	c.Body().Set("err", err.Error())

	return
}

// SetBuildStep tells where the build failed: the step (build, login or
// push), the service, the step's exit code (0 when unknown) and whether
// the user interrupted it. A panel that does not know these fields ignores them.
// A step or service longer than deploy/error takes is cut to fit.
func (c *DeployError) SetBuildStep(step, service string, exitCode int, cancelled bool) {
	if step != "" {
		c.Body().Set("step", truncateChars(step, deployErrorMaxStep))
	}

	if service != "" {
		c.Body().Set("service", truncateChars(service, deployErrorMaxService))
	}

	if exitCode != 0 {
		c.Body().Set("exit_code", fmt.Sprintf("%d", exitCode))
	}

	if cancelled {
		c.Body().Set("cancelled", "1")
	}
}

// Run calls deploy/error in the Kool Dev API
func (c *DeployError) Run() (resp *DeployErrorResponse, err error) {
	resp = &DeployErrorResponse{}
	c.SetResponseReceiver(resp)
	err = c.DoCall()
	return
}

// truncateChars cuts s to its first max characters (UTF-8 code points, as
// the API counts them), leaving the bytes it keeps untouched
func truncateChars(s string, max int) string {
	if utf8.RuneCountInString(s) <= max {
		return s
	}

	var count int
	for i := range s {
		if count == max {
			return s[:i]
		}
		count++
	}

	return s
}
