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
// Side, Progress and RunningCheck come from panels that follow a deploy as
// it rolls out; older panels send none of them, and nil (or "") means
// nothing is known.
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

	// Side tells whose side a failure is on: "app", "cluster" (the cluster
	// stopped working, nobody's fault) or "kool"; empty unless it failed
	Side         string              `json:"side"`
	Progress     *DeployProgress     `json:"progress"`
	RunningCheck *DeployRunningCheck `json:"running_check"`
}

// DeployProgress tells where a deploy is: its step, how long it has been
// there and whether it is moving (State: "ok", "slow", "stalled" or
// "recovering")
type DeployProgress struct {
	Step               string                       `json:"step"`
	StepLabel          string                       `json:"step_label"`
	ElapsedSeconds     int                          `json:"elapsed_seconds"`
	StepElapsedSeconds int                          `json:"step_elapsed_seconds"`
	ExpectedSeconds    *int                         `json:"expected_seconds"`
	State              string                       `json:"state"`
	Pods               map[string]DeployServicePods `json:"pods"`
	Stall              *DeployStall                 `json:"stall"`
	DeadlineAt         string                       `json:"deadline_at"`

	// HasElapsed tells whether Kool.dev Cloud sent ElapsedSeconds
	HasElapsed bool `json:"-"`
}

// DeployServicePods counts the ready pods of a service being rolled out
type DeployServicePods struct {
	Ready      int    `json:"ready"`
	Desired    int    `json:"desired"`
	ObservedAt string `json:"observed_at"`
}

// DeployStall explains the latest stall of a deploy; it is kept once the
// stall ends, with EndedAt set
type DeployStall struct {
	Since              string             `json:"since"`
	EndedAt            string             `json:"ended_at"`
	Seconds            int                `json:"seconds"`
	Reason             string             `json:"reason"`
	Side               string             `json:"side"`
	Message            string             `json:"message"`
	Readings           string             `json:"readings"`
	BYOC               bool               `json:"byoc"`
	FixCommand         string             `json:"fix_command"`
	Action             *DeployStallAction `json:"action"`
	TeamNotifiedAt     string             `json:"team_notified_at"`
	KoolTeamNotifiedAt string             `json:"kool_team_notified_at"`
}

// DeployStallAction is what can be done about a stall from the deploy page
type DeployStallAction struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	URL   string `json:"url"`
}

// DeployRunningCheck tells what is actually running once the cluster
// answers again after a deploy failed on its side; information only, it
// never changes the outcome of the deploy. Status is "pending", "done" or
// "gave_up".
type DeployRunningCheck struct {
	Status    string `json:"status"`
	CheckedAt string `json:"checked_at"`
	Running   string `json:"running"`
	Message   string `json:"message"`
}

// IsStalled tells whether the deploy is stuck right now
func (p *DeployProgress) IsStalled() bool {
	return p != nil && p.State == "stalled"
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
