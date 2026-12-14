package api

import (
	"encoding/json"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestDeployStatusResponseDecodesPanelShape(t *testing.T) {
	raw := []byte(`{
		"id": 42,
		"status": "failed",
		"type": "local",
		"url": "https://app.example.com",
		"error": "Error building images",
		"started_at": "2026-11-27T10:00:00+00:00",
		"completed_at": "2026-11-27T10:05:00+00:00",
		"services": [{"name": "app", "type": "web", "size": "small"}],
		"wordpress_credentials": null
	}`)

	resp := &DeployStatusResponse{}
	if err := json.Unmarshal(raw, resp); err != nil {
		t.Fatalf("unexpected error decoding status: %v", err)
	}

	if resp.ID != 42 || resp.Status != "failed" || resp.Type != "local" || resp.Url != "https://app.example.com" {
		t.Errorf("bad decoded status: %+v", resp)
	}

	if resp.Error != "Error building images" || resp.Hint != "" || resp.Detail != "" {
		t.Errorf("bad decoded error fields: %+v", resp)
	}

	if resp.StartedAt != "2026-11-27T10:00:00+00:00" || resp.CompletedAt != "2026-11-27T10:05:00+00:00" {
		t.Errorf("bad decoded timestamps: %+v", resp)
	}

	if len(resp.Services) != 1 || resp.Services[0] != (DeployStatusService{"app", "web", "small"}) {
		t.Errorf("bad decoded services: %+v", resp.Services)
	}

	// while running, the panel sends nulls for the fields it does not know yet
	resp = &DeployStatusResponse{}
	if err := json.Unmarshal([]byte(`{"id": 42, "status": "deploying", "url": null, "error": null, "completed_at": null, "services": []}`), resp); err != nil {
		t.Fatalf("unexpected error decoding status with nulls: %v", err)
	}

	if resp.Status != "deploying" || resp.Url != "" || resp.Error != "" || resp.CompletedAt != "" {
		t.Errorf("bad decoded running status: %+v", resp)
	}
}

// TestDeployStatusDecodesEveryPanelShape goes through DoCall with every shape
// the deploy status endpoint can answer with: the released panel's (without
// hint and detail) and the panel's that explains failures (with them).
func TestDeployStatusDecodesEveryPanelShape(t *testing.T) {
	const (
		startedAt   = "2026-11-27T10:00:00+00:00"
		completedAt = "2026-11-27T10:05:00+00:00"
	)

	cases := []struct {
		name     string
		raw      string
		expected DeployStatusResponse
	}{
		{
			name: "running, nothing known yet",
			raw: `{"id": 7, "status": "building", "type": "deploy", "url": "https://app.example.com",
				"error": null, "started_at": "` + startedAt + `", "completed_at": null,
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "building", Type: "deploy", Url: "https://app.example.com",
				StartedAt: startedAt, Services: []DeployStatusService{}},
		},
		{
			name: "legacy deploy without a type",
			raw: `{"id": 7, "status": "deploying", "type": null, "url": "https://app.example.com",
				"error": null, "started_at": "` + startedAt + `", "completed_at": null,
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "deploying", Url: "https://app.example.com",
				StartedAt: startedAt, Services: []DeployStatusService{}},
		},
		{
			name: "success, with a service inheriting the default size",
			raw: `{"id": 7, "status": "success", "type": "deploy", "url": "https://app.example.com",
				"error": null, "started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [{"name": "app", "type": "service", "size": "2xlarge"}, {"name": "worker", "type": "daemon", "size": null}],
				"wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "success", Type: "deploy", Url: "https://app.example.com",
				StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{{"app", "service", "2xlarge"}, {"worker", "daemon", ""}}},
		},
		{
			name: "WordPress success, with its credentials",
			raw: `{"id": 7, "status": "success", "type": "deploy", "url": "https://wp.example.com",
				"error": null, "started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [{"name": "wordpress", "type": "service", "size": "small"}],
				"wordpress_credentials": {"url": "https://wp.example.com/wp-admin", "username": "admin", "password": "not-a-real-one"}}`,
			expected: DeployStatusResponse{ID: 7, Status: "success", Type: "deploy", Url: "https://wp.example.com",
				StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{{"wordpress", "service", "small"}}},
		},
		{
			name: "failed, with no error found in the log",
			raw: `{"id": 7, "status": "failed", "type": "deploy", "url": "https://app.example.com",
				"error": null, "started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "failed", Type: "deploy", Url: "https://app.example.com",
				StartedAt: startedAt, CompletedAt: completedAt, Services: []DeployStatusService{}},
		},
		{
			name: "failed, with the last error line",
			raw: `{"id": 7, "status": "failed", "type": "deploy", "url": "https://app.example.com",
				"error": "UPGRADE FAILED: context deadline exceeded", "started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "failed", Type: "deploy", Url: "https://app.example.com",
				Error: "UPGRADE FAILED: context deadline exceeded", StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{}},
		},
		{
			name: "timed out, with the last error line",
			raw: `{"id": 7, "status": "timedout", "type": "deploy", "url": "https://app.example.com",
				"error": "Timeout building images for deploy.", "started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "timedout", Type: "deploy", Url: "https://app.example.com",
				Error: "Timeout building images for deploy.", StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{}},
		},
		{
			name:     "without a services list",
			raw:      `{"id": 7, "status": "creating", "started_at": "` + startedAt + `"}`,
			expected: DeployStatusResponse{ID: 7, Status: "creating", StartedAt: startedAt},
		},
		{
			name: "failed, explained with error, hint and detail",
			raw: `{"id": 7, "status": "failed", "type": "deploy", "url": "https://app.example.com",
				"error": "UPGRADE FAILED: pre-upgrade hooks failed: 1 error occurred:",
				"hint": "A release hook job failed: check its output.",
				"detail": "job app-before0 failed: BackoffLimitExceeded",
				"started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [{"name": "app", "type": "service", "size": "medium"}], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "failed", Type: "deploy", Url: "https://app.example.com",
				Error:     "UPGRADE FAILED: pre-upgrade hooks failed: 1 error occurred:",
				Hint:      "A release hook job failed: check its output.",
				Detail:    "job app-before0 failed: BackoffLimitExceeded",
				StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{{"app", "service", "medium"}}},
		},
		{
			name: "failed, explained with an error only",
			raw: `{"id": 7, "status": "failed", "type": "deploy", "url": "https://app.example.com",
				"error": "Error building images: exit status 1", "hint": null, "detail": null,
				"started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "failed", Type: "deploy", Url: "https://app.example.com",
				Error: "Error building images: exit status 1", StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{}},
		},
		{
			name: "failed, classified with a code and its docs page",
			raw: `{"id": 7, "status": "failed", "type": "deploy", "url": "https://app.example.com",
				"error": "UPGRADE FAILED: context deadline exceeded", "hint": "Give service web a bigger size.",
				"detail": "web: OOMKilled (limit 512Mi)", "code": "out-of-memory", "category": "oom",
				"stage": "rollout", "platform_side": false, "docs_url": "https://kool.dev/errors/out-of-memory",
				"started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "failed", Type: "deploy", Url: "https://app.example.com",
				Error: "UPGRADE FAILED: context deadline exceeded", Hint: "Give service web a bigger size.",
				Detail: "web: OOMKilled (limit 512Mi)", Code: "out-of-memory", Category: "oom", Stage: "rollout",
				DocsURL: "https://kool.dev/errors/out-of-memory", StartedAt: startedAt, CompletedAt: completedAt,
				Services: []DeployStatusService{}},
		},
		{
			name: "success, with no failure to explain",
			raw: `{"id": 7, "status": "success", "type": "deploy", "url": "https://app.example.com",
				"error": null, "hint": null, "detail": null,
				"started_at": "` + startedAt + `", "completed_at": "` + completedAt + `",
				"services": [], "wordpress_credentials": null}`,
			expected: DeployStatusResponse{ID: 7, Status: "success", Type: "deploy", Url: "https://app.example.com",
				StartedAt: startedAt, CompletedAt: completedAt, Services: []DeployStatusService{}},
		},
	}

	oldHTTPRequester := httpRequester
	defer func() { httpRequester = oldHTTPRequester }()

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			httpRequester = &fakeHTTP{resp: &http.Response{
				StatusCode: http.StatusOK,
				Body:       io.NopCloser(strings.NewReader(tc.raw)),
			}}

			endpoint := newFakeDefaultEndpoint("GET")
			endpoint.env.Set("KOOL_API_TOKEN", "fake token")

			status := &DeployStatus{Endpoint: endpoint}
			status.SetPath("deploy/7/status")

			resp, err := status.Run()
			if err != nil {
				t.Fatalf("unexpected error decoding status: %v", err)
			}

			if !reflect.DeepEqual(*resp, tc.expected) {
				t.Errorf("bad decoded status:\n got: %+v\nwant: %+v", *resp, tc.expected)
			}
		})
	}
}

// TestDeployStatusDecodesProgress decodes what a panel that follows the
// rollout adds (DX-14), and the nulls it sends when it knows nothing
func TestDeployStatusDecodesProgress(t *testing.T) {
	raw := []byte(`{
		"id": 44417, "status": "deploying", "side": null,
		"progress": {
			"step": "rollout", "step_label": "Rolling out", "elapsed_seconds": 222, "step_elapsed_seconds": 181,
			"expected_seconds": 120, "state": "stalled",
			"pods": {"app": {"ready": 0, "desired": 1, "observed_at": "2026-01-15T10:03:02Z"}},
			"stall": {
				"since": "2026-01-15T10:04:10Z", "ended_at": null, "seconds": 74, "reason": "cluster_api_unreachable",
				"side": "cluster", "message": "The Kubernetes API of cluster node-1 stopped answering.",
				"readings": "load 9 on 2 CPUs", "byoc": true, "fix_command": "sudo systemctl restart k0scontroller",
				"action": {"id": "restart_control_plane", "label": "Restart the control plane", "url": "https://kool.dev/deploys/1#stall"},
				"team_notified_at": "2026-01-15T10:04:11Z", "kool_team_notified_at": null
			},
			"deadline_at": "2026-01-15T10:12:30Z"
		},
		"running_check": {"status": "done", "checked_at": "2026-01-15T10:15:00Z", "running": "previous", "message": "Your previous version is running (app 1/1 ready)."}
	}`)

	resp := &DeployStatusResponse{}
	if err := json.Unmarshal(raw, resp); err != nil {
		t.Fatalf("unexpected error decoding status: %v", err)
	}

	p := resp.Progress
	if p == nil || p.Step != "rollout" || p.StepLabel != "Rolling out" || p.ElapsedSeconds != 222 || p.StepElapsedSeconds != 181 ||
		p.ExpectedSeconds == nil || *p.ExpectedSeconds != 120 || p.State != "stalled" || p.DeadlineAt != "2026-01-15T10:12:30Z" || !p.IsStalled() || !p.HasElapsed {
		t.Fatalf("bad decoded progress: %+v", p)
	}

	if pods := p.Pods["app"]; pods != (DeployServicePods{0, 1, "2026-01-15T10:03:02Z"}) {
		t.Errorf("bad decoded pods: %+v", p.Pods)
	}

	s := p.Stall
	if s == nil || s.Seconds != 74 || s.Reason != "cluster_api_unreachable" || s.Side != "cluster" || !s.BYOC || s.EndedAt != "" ||
		s.FixCommand != "sudo systemctl restart k0scontroller" || s.Action == nil || s.Action.URL != "https://kool.dev/deploys/1#stall" ||
		s.TeamNotifiedAt != "2026-01-15T10:04:11Z" || s.KoolTeamNotifiedAt != "" {
		t.Errorf("bad decoded stall: %+v", s)
	}

	if c := resp.RunningCheck; c == nil || c.Status != "done" || c.Running != "previous" || c.Message != "Your previous version is running (app 1/1 ready)." {
		t.Errorf("bad decoded running check: %+v", c)
	}

	// before anything is known, and on deploys created before DX-14
	resp = &DeployStatusResponse{}
	if err := json.Unmarshal([]byte(`{"id": 1, "status": "failed", "side": "app", "progress": null, "running_check": null}`), resp); err != nil {
		t.Fatalf("unexpected error decoding status: %v", err)
	}

	if resp.Side != "app" || resp.Progress != nil || resp.RunningCheck != nil || resp.Progress.IsStalled() {
		t.Errorf("bad decoded status without progress: %+v", resp)
	}

	resp = &DeployStatusResponse{}
	if err := json.Unmarshal([]byte(`{"id": 1, "status": "deploying", "progress": {"step": "queued", "expected_seconds": null, "state": "ok", "pods": {}, "stall": null, "deadline_at": null}}`), resp); err != nil {
		t.Fatalf("unexpected error decoding status: %v", err)
	}

	if p := resp.Progress; p == nil || p.ExpectedSeconds != nil || p.Stall != nil || p.DeadlineAt != "" || len(p.Pods) != 0 || p.IsStalled() || p.HasElapsed {
		t.Errorf("bad decoded queued progress: %+v", resp.Progress)
	}
}

// TestDeployStatusToleratesOddExtras checks that the extras of a status in
// a shape the CLI does not expect never fail the status check
func TestDeployStatusToleratesOddExtras(t *testing.T) {
	decode := func(raw string) *DeployStatusResponse {
		t.Helper()
		resp := &DeployStatusResponse{}
		if err := json.Unmarshal([]byte(raw), resp); err != nil {
			t.Fatalf("unexpected error decoding %s: %v", raw, err)
		}
		return resp
	}

	// PHP sends an empty map as a list, numbers may come as floats or
	// strings, booleans as numbers
	resp := decode(`{"id": 1, "status": "deploying", "progress": {"step": "rollout", "state": "stalled", "pods": [],
		"elapsed_seconds": 222.0, "step_elapsed_seconds": "181", "expected_seconds": 120.0,
		"stall": {"since": "2026-01-15T10:02:50Z", "seconds": 74.4, "side": "cluster", "byoc": 1, "action": "restart"}}}`)

	p := resp.Progress
	if p == nil || p.Pods == nil || len(p.Pods) != 0 || p.ElapsedSeconds != 222 || p.StepElapsedSeconds != 181 ||
		p.ExpectedSeconds == nil || *p.ExpectedSeconds != 120 {
		t.Fatalf("bad lenient progress: %+v", p)
	}

	if s := p.Stall; s == nil || s.Seconds != 74 || !s.BYOC || s.Side != "cluster" || s.Action != nil {
		t.Errorf("bad lenient stall: %+v", p.Stall)
	}

	// an elapsed_seconds sent as null is not known
	if p := decode(`{"id": 1, "status": "deploying", "progress": {"elapsed_seconds": null}}`).Progress; p == nil || p.HasElapsed {
		t.Errorf("expected a null elapsed_seconds not known; got %+v", p)
	}

	// a service it cannot read is left out, the others are kept
	resp = decode(`{"id": 1, "status": "deploying", "progress": {"step": "rollout", "pods": {"app": {"ready": "x"}, "worker": {"ready": 1.0, "desired": 1}}, "stall": "?"}}`)
	if p := resp.Progress; p == nil || len(p.Pods) != 1 || p.Pods["worker"].Ready != 1 || p.Stall != nil {
		t.Errorf("bad lenient pods: %+v", resp.Progress)
	}

	// extras it cannot read at all are nil, the status itself is kept
	for _, raw := range []string{
		`{"id": 1, "status": "deploying", "progress": "rolling out", "running_check": []}`,
		`{"id": 1, "status": "deploying", "progress": {"step": 1}, "running_check": {"status": 2}}`,
		`{"id": 1, "status": "deploying", "progress": {"elapsed_seconds": "soon"}}`,
		`{"id": 1, "status": "deploying", "progress": {"stall": {"byoc": "maybe"}}}`,
	} {
		resp = decode(raw)
		if resp.ID != 1 || resp.Status != "deploying" || resp.RunningCheck != nil {
			t.Errorf("expected the status kept and the odd extras left out for %s; got %+v", raw, resp)
		}
		if strings.Contains(raw, `"stall"`) {
			if resp.Progress == nil || resp.Progress.Stall != nil {
				t.Errorf("expected only the stall left out for %s; got %+v", raw, resp.Progress)
			}
		} else if resp.Progress != nil {
			t.Errorf("expected the progress left out for %s; got %+v", raw, resp.Progress)
		}
	}

	// the status itself must still be read as before
	if err := json.Unmarshal([]byte(`{"id": "x", "status": "deploying"}`), &DeployStatusResponse{}); err == nil {
		t.Error("expected an unreadable status to fail as before")
	}
}
