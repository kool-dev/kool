package api

import "fmt"

// DeployCreate consumes the API endpoint to create a new deployment
type DeployStatus struct {
	Endpoint
}

// DeployStatusService holds a service listed in the deploy status
type DeployStatusService struct {
	Name string `json:"name"`
	Type string `json:"type"`
	Size string `json:"size"`
}

// DeployStatusResponse holds data returned from the deploy status endpoint.
// Error is only set once a deploy has failed or timed out; Hint and Detail
// are optional extras explaining the failure, printed when present.
// Code, Category, Stage and DocsURL classify the failure: a stable code, its
// category, where the deploy stopped and the page saying how to fix it.
// Panels that do not classify failures leave them all empty.
type DeployStatusResponse struct {
	ID          int                   `json:"id"`
	Status      string                `json:"status"`
	Type        string                `json:"type"`
	Url         string                `json:"url"`
	Error       string                `json:"error"`
	Hint        string                `json:"hint"`
	Detail      string                `json:"detail"`
	Code        string                `json:"code"`
	Category    string                `json:"category"`
	Stage       string                `json:"stage"`
	DocsURL     string                `json:"docs_url"`
	StartedAt   string                `json:"started_at"`
	CompletedAt string                `json:"completed_at"`
	Services    []DeployStatusService `json:"services"`
}

// IsCancelled tells whether the deploy was cancelled rather than failed
func (r *DeployStatusResponse) IsCancelled() bool {
	return r.Status == "cancelled" || r.Category == "cancelled"
}

// NewDeployCreate creates a new DeployCreate instance
func NewDeployStatus(created *DeployCreateResponse) (c *DeployStatus) {
	c = &DeployStatus{
		Endpoint: NewDefaultEndpoint("GET"),
	}

	c.SetPath(fmt.Sprintf("deploy/%d/status", created.Deploy.ID))

	return
}

// Run calls deploy/?/status in the Kool Dev API
func (c *DeployStatus) Run() (resp *DeployStatusResponse, err error) {
	resp = &DeployStatusResponse{}

	c.SetResponseReceiver(resp)

	err = c.DoCall()

	return
}
