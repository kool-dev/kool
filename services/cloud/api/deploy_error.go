package api

import "fmt"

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
func (c *DeployError) SetBuildStep(step, service string, exitCode int, cancelled bool) {
	if step != "" {
		c.Body().Set("step", step)
	}

	if service != "" {
		c.Body().Set("service", service)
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
