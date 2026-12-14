package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/briandowns/spinner"
)

var updateGolden = flag.Bool("update-golden", false, "rewrite the golden files of the deploy output tests")

// deployStart is when the fake deploys of these tests start
var deployStart = time.Date(2026, 1, 15, 10, 0, 0, 0, time.UTC)

const deployDeadline = "2026-01-15T10:12:30Z"

// statusAt is what the panel answers from at on, polled every 2 seconds
// until until (once when until is 0). An active stall gets older on each
// poll, as the panel reports it.
type statusAt struct {
	at, until time.Duration
	status    api.DeployStatusResponse
}

// fakeClock is the clock of a test, moved by the status checks
type fakeClock struct{ now time.Time }

func (c *fakeClock) Now() time.Time { return c.now }

// recordedLiveLine is a spinner line that records what it is told
type recordedLiveLine struct {
	texts []string
	above int
}

func (l *recordedLiveLine) SetText(text string) { l.texts = append(l.texts, text) }
func (l *recordedLiveLine) Above(print func())  { l.above++; print() }

// bufferedKoolDeploy is a KoolDeploy whose output, without a terminal,
// goes to the returned buffer as a user would read it
func bufferedKoolDeploy(t *testing.T) (*KoolDeploy, *bytes.Buffer) {
	t.Setenv("KOOL_OUTPUT", "")
	t.Setenv("NO_COLOR", "1")

	var out bytes.Buffer
	sh := shell.NewShell()
	sh.SetOutStream(&out)
	sh.SetErrStream(&out)

	deploy := fakeKoolDeploy("")
	deploy.shell = sh

	return deploy, &out
}

// expandStatuses turns a timeline into the statuses of every poll
func expandStatuses(timeline []statusAt) (times []time.Duration, statuses []*api.DeployStatusResponse) {
	for _, step := range timeline {
		until := step.until
		if until < step.at {
			until = step.at
		}

		for at := step.at; at <= until; at += deployStatusPollInterval {
			status := step.status
			if step.status.Progress != nil {
				progress := *step.status.Progress
				if progress.Stall != nil {
					stall := *progress.Stall
					if stall.EndedAt == "" {
						stall.Seconds += int((at - step.at) / time.Second)
					}
					progress.Stall = &stall
				}
				status.Progress = &progress
			}

			times = append(times, at)
			statuses = append(statuses, &status)
		}
	}

	return
}

// watchDeploy runs the deploy wait as `kool cloud deploy` does, with the
// given timeline, and returns what it printed, then the error main prints
func watchDeploy(t *testing.T, timeline []statusAt, live liveLine) (output string, err error) {
	deploy, out := bufferedKoolDeploy(t)
	clock := &fakeClock{deployStart}
	times, statuses := expandStatuses(timeline)

	watch := newDeployWatch(deploy.Shell(), clock.Now, live)

	var polls int
	fetch := func() (*api.DeployStatusResponse, error) {
		clock.now = deployStart.Add(times[polls])
		polls++
		return statuses[polls-1], nil
	}

	var result deployWaitResult
	result.status, result.err = deploy.pollDeployStatus(context.Background(), fetch, func(time.Duration) {}, watch)

	if polls != len(statuses) {
		t.Fatalf("expected %d status checks; got %d", len(statuses), polls)
	}

	finishes := make(chan deployWaitResult, 1)
	finishes <- result

	if err = deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		// as main prints it
		deploy.Shell().Println(err)
	}

	return out.String(), err
}

// assertGolden compares output with testdata/deploy_wait/<name>.golden
func assertGolden(t *testing.T, name, output string) {
	t.Helper()

	path := filepath.Join("testdata", "deploy_wait", name+".golden")

	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(output), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	expected, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("missing golden file %s (run the tests with -update-golden): %v", path, err)
	}

	if output != string(expected) {
		t.Errorf("output differs from %s\n--- expected\n%s\n--- got\n%s", path, expected, output)
	}
}

func intPtr(i int) *int { return &i }

func deploying(step, label, state string, pods map[string]api.DeployServicePods, stall *api.DeployStall) api.DeployStatusResponse {
	if pods == nil {
		pods = map[string]api.DeployServicePods{}
	}

	progress := &api.DeployProgress{Step: step, StepLabel: label, State: state, Pods: pods, Stall: stall, DeadlineAt: deployDeadline}
	if step == "rollout" {
		progress.ExpectedSeconds = intPtr(100)
	}

	return api.DeployStatusResponse{ID: 44417, Status: "deploying", Progress: progress}
}

func pods(counts ...int) map[string]api.DeployServicePods {
	names := []string{"app", "worker"}
	out := map[string]api.DeployServicePods{}

	for i := 0; i+1 < len(counts); i += 2 {
		out[names[i/2]] = api.DeployServicePods{Ready: counts[i], Desired: counts[i+1], ObservedAt: "2026-01-15T10:03:02Z"}
	}

	return out
}

// clusterStall is a cluster that stopped answering at 10:02:50 (the last
// answer of its API), found stuck 34s later; once the stall ends the panel
// no longer offers the fix
func clusterStall(seconds int, endedAt string) *api.DeployStall {
	stall := &api.DeployStall{
		Since: "2026-01-15T10:02:50Z", EndedAt: endedAt, Seconds: seconds, Reason: "node_overloaded", Side: "cluster",
		Message:    "The Kubernetes API of cluster node-1 stopped answering.",
		Readings:   "memory pressure 61% · I/O pressure 88% · swap 92% full · load 9 on 2 CPUs",
		BYOC:       true,
		FixCommand: "sudo systemctl restart k0scontroller",
		Action:     &api.DeployStallAction{ID: "restart_control_plane", Label: "Restart the control plane", URL: "https://kool.dev/deploys/44417#stall"},

		TeamNotifiedAt: "2026-01-15T10:03:25Z", KoolTeamNotifiedAt: "2026-01-15T10:03:25Z",
	}

	if endedAt != "" {
		stall.Action, stall.FixCommand = nil, ""
	}

	return stall
}

// beforeRollout is the start every timeline shares
var beforeRollout = []statusAt{
	{at: 1 * time.Second, status: deploying("connect", "Connecting", "ok", nil, nil)},
	{at: 4 * time.Second, until: 8 * time.Second, status: deploying("prepare", "Preparing", "ok", nil, nil)},
	{at: 10 * time.Second, status: deploying("dry_run", "Dry run", "ok", nil, nil)},
}

func timeline(steps ...statusAt) []statusAt {
	return append(append([]statusAt{}, beforeRollout...), steps...)
}

func failedStatus(side string, stall *api.DeployStall, check *api.DeployRunningCheck) api.DeployStatusResponse {
	return api.DeployStatusResponse{
		ID: 44417, Status: "failed", Side: side,
		Error:   `UPGRADE FAILED: an error occurred while rolling back the release: Kubernetes cluster unreachable: Get "https://203.0.113.10:6443/version": dial tcp 203.0.113.10:6443: connect: connection refused`,
		Hint:    "Restart the control plane from the deploy page, then deploy again.",
		Code:    "cluster-unhealthy",
		DocsURL: "https://kool.dev/errors/cluster-unhealthy",
		Progress: &api.DeployProgress{Step: "rollout", StepLabel: "Rolling out", State: "stalled", Pods: pods(0, 1),
			Stall: stall, DeadlineAt: deployDeadline},
		RunningCheck: check,
	}
}

// the mockups of the DX-14 plan (§1.3.2) as the contract adjusted them,
// rendered without a terminal
func TestDeployWaitGolden(t *testing.T) {
	appStall := &api.DeployStall{Since: "2026-01-15T10:00:11Z", Seconds: 229, Reason: "rollout_no_progress", Side: "app",
		Message: "app 0/1 ready; app: readiness probe failed: connection refused on :80"}
	koolStall := &api.DeployStall{Since: "2026-01-15T10:03:24Z", Seconds: 0, Reason: "worker_wait", Side: "kool",
		Message:            "The deploy is waiting for a Kool deploy worker to pick it up.",
		KoolTeamNotifiedAt: "2026-01-15T10:03:25Z"}

	cases := map[string][]statusAt{
		"normal": timeline(
			statusAt{at: 11 * time.Second, until: 50 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 2, 0, 1), nil)},
			statusAt{at: 52 * time.Second, until: 66 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(1, 2, 1, 1), nil)},
			statusAt{at: 67 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
		),
		"slow": timeline(
			statusAt{at: 11 * time.Second, until: 118 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 120 * time.Second, until: 190 * time.Second, status: deploying("rollout", "Rolling out", "slow", pods(0, 1), nil)},
			statusAt{at: 192 * time.Second, until: 200 * time.Second, status: deploying("finalize", "Finalizing", "ok", pods(1, 1), nil)},
			statusAt{at: 202 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
		),
		"stalled-cluster-byoc": timeline(
			statusAt{at: 11 * time.Second, until: 118 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 120 * time.Second, until: 202 * time.Second, status: deploying("rollout", "Rolling out", "slow", pods(0, 1), nil)},
			statusAt{at: 204 * time.Second, until: 423 * time.Second, status: deploying("rollout", "Rolling out", "stalled", nil, clusterStall(34, ""))},
			statusAt{at: 425 * time.Second, until: 438 * time.Second, status: deploying("rollout", "Rolling out", "recovering", pods(0, 1), clusterStall(255, "2026-01-15T10:07:05Z"))},
			statusAt{at: 440 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
		),
		"stalled-kool-side": timeline(
			statusAt{at: 11 * time.Second, until: 202 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 204 * time.Second, until: 300 * time.Second, status: deploying("rollout", "Rolling out", "stalled", pods(0, 1), koolStall)},
			statusAt{at: 302 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
		),
		"stalled-app-side": timeline(
			statusAt{at: 11 * time.Second, until: 238 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 240 * time.Second, until: 300 * time.Second, status: deploying("rollout", "Rolling out", "stalled", pods(0, 1), appStall)},
			statusAt{at: 302 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "failed", Side: "app",
				Error:    "UPGRADE FAILED: context deadline exceeded",
				Hint:     "Service app never became ready: its readiness probe fails.",
				Detail:   "app: readiness probe failed: connection refused on :80",
				Code:     "not-ready",
				Category: "probe",
				DocsURL:  "https://kool.dev/errors/not-ready",
				Progress: &api.DeployProgress{Step: "rollout", StepLabel: "Rolling out", State: "stalled", Pods: pods(0, 1),
					Stall: appStall, DeadlineAt: deployDeadline}}},
		),
		"failed-after-stall-check-pending": timeline(
			statusAt{at: 11 * time.Second, until: 202 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 204 * time.Second, until: 300 * time.Second, status: deploying("rollout", "Rolling out", "stalled", pods(0, 1), clusterStall(34, ""))},
			statusAt{at: 302 * time.Second, status: failedStatus("cluster", clusterStall(132, "2026-01-15T10:05:02Z"), &api.DeployRunningCheck{Status: "pending"})},
		),
		"failed-after-stall-check-done": timeline(
			statusAt{at: 11 * time.Second, until: 202 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 1), nil)},
			statusAt{at: 204 * time.Second, until: 300 * time.Second, status: deploying("rollout", "Rolling out", "stalled", pods(0, 1), clusterStall(34, ""))},
			statusAt{at: 302 * time.Second, status: failedStatus("cluster", clusterStall(132, "2026-01-15T10:05:02Z"), &api.DeployRunningCheck{
				Status: "done", CheckedAt: "2026-01-15T10:09:00Z", Running: "mixed",
				Message: "The new version's pods came up, but the deploy was rolled back: your previous version is running."})},
		),
	}

	for name, steps := range cases {
		t.Run(name, func(t *testing.T) {
			output, _ := watchDeploy(t, steps, nil)
			assertGolden(t, name, output)

			if strings.Contains(output, "[REDACTED]") {
				t.Errorf("nothing in these outputs is a credential; got %s", output)
			}
		})
	}
}

// a panel without progress (older than DX-14) renders as the CLI always
// did: a line per status change, never a heartbeat, and the failure as is
func TestDeployWaitOldPanelUnchanged(t *testing.T) {
	failed := api.DeployStatusResponse{ID: 44417, Status: "failed", Error: "UPGRADE FAILED: context deadline exceeded",
		Hint: "give service web a bigger size", Detail: "web: OOMKilled (limit 512Mi)", Code: "out-of-memory", DocsURL: "https://kool.dev/errors/out-of-memory"}

	output, err := watchDeploy(t, []statusAt{
		{at: 0, until: 30 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "building"}},
		{at: 32 * time.Second, until: 10 * time.Minute, status: api.DeployStatusResponse{ID: 44417, Status: "deploying"}},
		{at: 10*time.Minute + 2*time.Second, status: failed},
	}, nil)

	expected := "  > deploy: building\n  > deploy: deploying\n  > deploy: failed\n" +
		"deploy failed: UPGRADE FAILED: context deadline exceeded\nHint: give service web a bigger size\nDetail: web: OOMKilled (limit 512Mi)\n" +
		"Error code: out-of-memory (how to fix it: https://kool.dev/errors/out-of-memory)\nLogs available at: https://kool.dev/deploys/44417\n"

	if output != expected {
		t.Errorf("expected the output of an older panel unchanged\n--- expected\n%s\n--- got\n%s", expected, output)
	}

	assertGolden(t, "old-panel", output)

	// and the same error as 3.10.0 gave, field by field
	var fielded shell.FieldsError
	if !errors.As(err, &fielded) || fielded.Flags != nil || fielded.Fields["side"] != "" {
		t.Errorf("expected no side nor stalled for an older panel; got %#v", fielded)
	}
}

// without a terminal the output never stays silent for more than a minute
// while a panel reports progress
func TestDeployWaitHeartbeat(t *testing.T) {
	output, _ := watchDeploy(t, timeline(
		statusAt{at: 11 * time.Second, until: 260 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(1, 2), nil)},
		statusAt{at: 262 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
	), nil)

	var heartbeats []string
	for _, l := range strings.Split(output, "\n") {
		if strings.HasPrefix(l, "  … ") {
			heartbeats = append(heartbeats, l)
		}
	}

	expected := []string{
		"  … 1:11 still rolling out (app 1/2 ready)",
		"  … 2:11 still rolling out (app 1/2 ready)",
		"  … 3:11 still rolling out (app 1/2 ready)",
		"  … 4:11 still rolling out (app 1/2 ready)",
	}
	if !reflect.DeepEqual(heartbeats, expected) {
		t.Errorf("expected a heartbeat 60s after the last line, every 60s; got %q in\n%s", heartbeats, output)
	}
}

// in a terminal the spinner line tells how it goes, updated on each poll,
// with no heartbeat lines; permanent lines are printed above it
func TestDeployWaitLiveLine(t *testing.T) {
	live := &recordedLiveLine{}

	output, _ := watchDeploy(t, timeline(
		statusAt{at: 11 * time.Second, until: 50 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(0, 2, 0, 1), nil)},
		statusAt{at: 52 * time.Second, until: 200 * time.Second, status: deploying("rollout", "Rolling out", "ok", pods(1, 2, 1, 1), nil)},
		statusAt{at: 204 * time.Second, until: 278 * time.Second, status: deploying("rollout", "Rolling out", "stalled", pods(1, 2, 1, 1), clusterStall(34, ""))},
		statusAt{at: 280 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
	), live)

	for _, expected := range []string{
		"connecting | 0:01",
		"rolling out | app 1/2 ready | worker 1/1 | 0:52",
		"stuck 1m48s | node overloaded | 4:38",
	} {
		found := false
		for _, text := range live.texts {
			found = found || text == expected
		}
		if !found {
			t.Errorf("expected the spinner line %q; got %q", expected, live.texts)
		}
	}

	if strings.Contains(output, "  … ") {
		t.Errorf("expected no heartbeat lines with a spinner; got\n%s", output)
	}

	// deploying, 4 step changes, the stall block, success
	if live.above != 7 {
		t.Errorf("expected 7 prints above the spinner line; got %d\n%s", live.above, output)
	}
}

// the status CLIs before 3.11.0 get while a deploy is stuck is not final:
// it is printed once per change and polling goes on
func TestDeployWaitStuckStatusOfOlderCLIs(t *testing.T) {
	stuck := "deploying (stuck 1m: cluster not answering, see https://kool.dev/deploys/44417)"

	output, err := watchDeploy(t, []statusAt{
		{at: 0, until: 60 * time.Second, status: api.DeployStatusResponse{Status: "deploying"}},
		{at: 62 * time.Second, until: 120 * time.Second, status: api.DeployStatusResponse{Status: stuck}},
		{at: 122 * time.Second, status: api.DeployStatusResponse{Status: "success"}},
	}, nil)

	if err != nil || !strings.HasPrefix(output, "  > deploy: deploying\n  > deploy: "+stuck+"\n  > deploy: success\n") {
		t.Errorf("unexpected output for the stuck status: %v\n%s", err, output)
	}
}

func TestDeployFailedErrorBySide(t *testing.T) {
	const logs = "https://kool.dev/deploys/1"

	kool := failedStatus("kool", nil, nil)
	kool.Error, kool.Code, kool.DocsURL, kool.Hint = "The deploy worker stopped.", "platform-timeout", "", ""
	kool.Progress = nil

	tests := []struct {
		status   api.DeployStatusResponse
		expected string
	}{
		{
			// no stall details, no running check yet: Kool says it will check
			api.DeployStatusResponse{Status: "failed", Side: "cluster", Error: "Kubernetes cluster unreachable"},
			"deploy failed: the cluster stopped answering during the release. Your app is not the cause.\n" +
				"Kool will check what is running once the cluster answers; the deploy page will show it: " + logs + "\n" +
				"Helm: Kubernetes cluster unreachable\nLogs available at: " + logs,
		},
		{
			api.DeployStatusResponse{Status: "timedout", Side: "cluster", RunningCheck: &api.DeployRunningCheck{Status: "gave_up", Message: "Kool could not check: the cluster is still not answering."}},
			"deploy timed out: the cluster stopped answering during the release. Your app is not the cause.\n" +
				"Kool could not check: the cluster is still not answering.\nLogs available at: " + logs,
		},
		{
			kool,
			"deploy failed on Kool's side.\nError: The deploy worker stopped.\nError code: platform-timeout\nLogs available at: " + logs,
		},
		{
			// no probe ran: the cluster could not be reached at all
			api.DeployStatusResponse{Status: "failed", Side: "cluster", Code: "cluster-unreachable", Error: "Kubernetes cluster unreachable",
				Progress: &api.DeployProgress{Step: "connect", State: "ok", Pods: map[string]api.DeployServicePods{}}},
			"deploy failed: the cluster could not be reached. Your app is not the cause.\n" +
				"Kool will check what is running once the cluster answers; the deploy page will show it: " + logs + "\n" +
				"Helm: Kubernetes cluster unreachable\nError code: cluster-unreachable\nLogs available at: " + logs,
		},
		{
			// the app's side reads as it always did
			api.DeployStatusResponse{Status: "failed", Side: "app", Error: "pods not ready", Hint: "check your app"},
			"deploy failed: pods not ready\nHint: check your app\nLogs available at: " + logs,
		},
		{
			// a cancelled deploy is not put on any side
			api.DeployStatusResponse{Status: "cancelled", Side: "kool", Error: "stopped"},
			"deploy cancelled: stopped\nLogs available at: " + logs,
		},
		{
			// what the panel says is redacted like the rest
			api.DeployStatusResponse{Status: "failed", Side: "cluster", Error: "dial mysql://app:hunter2@db failed",
				RunningCheck: &api.DeployRunningCheck{Status: "done", Message: "Your previous version is running; DB_PASSWORD=hunter2 was quoted."}},
			"deploy failed: the cluster stopped answering during the release. Your app is not the cause.\n" +
				"Your previous version is running; DB_PASSWORD=[REDACTED] was quoted.\nHelm: dial mysql://app:[REDACTED]@db failed\nLogs available at: " + logs,
		},
	}

	for _, tt := range tests {
		if err := deployFailedError(&tt.status, logs); err.Error() != tt.expected {
			t.Errorf("unexpected error\n--- expected\n%s\n--- got\n%s", tt.expected, err.Error())
		}
	}
}

// --output json gets whose side the failure is on and whether it got stuck
func TestDeployFailedErrorJSONFields(t *testing.T) {
	cases := []struct {
		status   api.DeployStatusResponse
		expected map[string]interface{}
	}{
		{failedStatus("cluster", clusterStall(132, "2026-01-15T10:05:02Z"), nil), map[string]interface{}{"side": "cluster", "stalled": true, "code": "cluster-unhealthy"}},
		{api.DeployStatusResponse{Status: "failed", Side: "app", Error: "boom", Progress: &api.DeployProgress{State: "ok"}}, map[string]interface{}{"side": "app", "stalled": false}},
		// an older panel tells neither
		{api.DeployStatusResponse{Status: "failed", Error: "boom", Code: "unknown-failure"}, map[string]interface{}{"code": "unknown-failure"}},
	}

	for _, tt := range cases {
		t.Setenv("KOOL_OUTPUT", "json")

		var out bytes.Buffer
		sh := shell.NewShell()
		sh.SetErrStream(&out)
		sh.Error(deployFailedError(&tt.status, "https://kool.dev/deploys/1"))

		var payload map[string]interface{}
		if err := json.Unmarshal(out.Bytes(), &payload); err != nil {
			t.Fatalf("invalid JSON error %q: %v", out.String(), err)
		}

		for key, value := range tt.expected {
			if payload[key] != value {
				t.Errorf("expected %s=%v; got %v", key, value, payload)
			}
		}

		for _, key := range []string{"side", "stalled"} {
			if _, expected := tt.expected[key]; !expected {
				if _, has := payload[key]; has {
					t.Errorf("expected no %s; got %v", key, payload)
				}
			}
		}
	}
}

func TestDeployWaitTimeout(t *testing.T) {
	deploy := fakeKoolDeploy("")

	if wait, fixed := deploy.deployWaitTimeout(); wait != 15*time.Minute || fixed {
		t.Errorf("expected the default timeout, following the panel; got %s %v", wait, fixed)
	}

	deploy.env.Set("KOOL_API_TIMEOUT", "20")
	if wait, fixed := deploy.deployWaitTimeout(); wait != 20*time.Minute || !fixed {
		t.Errorf("expected KOOL_API_TIMEOUT to set the timeout; got %s %v", wait, fixed)
	}

	deploy.flags.Timeout = 30
	if wait, fixed := deploy.deployWaitTimeout(); wait != 30*time.Minute || !fixed {
		t.Errorf("expected --timeout to set the timeout; got %s %v", wait, fixed)
	}
}

func TestDeployWaitTimerFollowsThePanel(t *testing.T) {
	now := deployStart
	deadline := now.Add(12*time.Minute + 30*time.Second)

	if wait := untilPanelDeadline(deadline, time.Time{}, now); wait != 17*time.Minute+30*time.Second {
		t.Errorf("expected to wait until %s past the deadline; got %s", deployDeadlineGrace, wait)
	}

	// counted on the panel's clock: one an hour behind this one is fine
	if wait := untilPanelDeadline(deadline, now, now.Add(time.Hour)); wait != 17*time.Minute+30*time.Second {
		t.Errorf("expected the time left counted on the panel's clock; got %s", wait)
	}

	// a deadline already past still gets the grace
	if wait := untilPanelDeadline(deadline, deadline.Add(time.Minute), now); wait != deployDeadlineGrace {
		t.Errorf("expected to wait at least %s; got %s", deployDeadlineGrace, wait)
	}

	timer := newDeployWaitTimer(15*time.Minute, false, now)
	defer timer.stop()

	timer.follow("not a time", now, now)
	if timer.wait != 15*time.Minute {
		t.Errorf("expected an invalid deadline ignored; got %s", timer.wait)
	}

	// the panel's clock says 3 minutes passed: 9m30s left + the grace is
	// less than the default timeout, which stays
	timer.follow(deployDeadline, now.Add(3*time.Minute), now)
	if timer.wait != 15*time.Minute {
		t.Errorf("expected the default timeout kept as it is longer; got %s", timer.wait)
	}

	// a later deadline extends the wait
	timer.follow("2026-01-15T10:20:00Z", now.Add(2*time.Minute), now.Add(time.Minute))
	if timer.wait != 23*time.Minute {
		t.Errorf("expected a later deadline to extend the wait; got %s", timer.wait)
	}

	// the same deadline polled later does not move the wait
	timer.follow("2026-01-15T10:20:00Z", now.Add(7*time.Minute), now.Add(5*time.Minute))
	if timer.wait != 23*time.Minute {
		t.Errorf("expected the same deadline to keep the wait; got %s", timer.wait)
	}

	// a deadline moved up brings the wait back, down to the default timeout
	timer.follow(deployDeadline, now.Add(9*time.Minute), now.Add(6*time.Minute))
	if timer.wait != 9*time.Minute {
		t.Errorf("expected a moved-up deadline to bring back the default timeout; got %s", timer.wait)
	}

	// and an absurd deadline extends it by an hour at most
	timer.follow("2027-01-15T10:00:00Z", now, now)
	if timer.wait != 15*time.Minute+deployDeadlineMaxExtension {
		t.Errorf("expected the extension capped; got %s", timer.wait)
	}

	// an earlier deadline never shortens the default timeout
	short := newDeployWaitTimer(15*time.Minute, false, now)
	defer short.stop()

	short.follow("2026-01-15T10:01:00Z", now, now)
	if short.wait != 15*time.Minute {
		t.Errorf("expected the panel never to shorten the default timeout; got %s", short.wait)
	}

	fixed := newDeployWaitTimer(30*time.Minute, true, now)
	defer fixed.stop()

	fixed.follow("2026-01-15T11:00:00Z", now, now)
	if fixed.wait != 30*time.Minute || fixed.deadline != "" {
		t.Errorf("expected a timeout set by the user to win; got %s", fixed.wait)
	}

	select {
	case <-timer.C():
		t.Error("expected the timer not fired yet")
	default:
	}
}

func TestDeployWatchTellsThePanelClock(t *testing.T) {
	deploy, _ := bufferedKoolDeploy(t)

	var got []time.Time
	watch := newDeployWatch(deploy.Shell(), func() time.Time { return deployStart }, nil)
	watch.onDeadline = func(deadlineAt string, panelNow, now time.Time) {
		got = append(got, panelNow)
	}

	status := deploying("rollout", "Rolling out", "ok", nil, nil)
	status.StartedAt = "2026-01-15T09:58:00+00:00"
	status.Progress.ElapsedSeconds, status.Progress.HasElapsed = 222, true
	watch.update(&status)

	// a negative elapsed time counts as none
	status.Progress.ElapsedSeconds = -50
	watch.update(&status)

	// without elapsed_seconds or started_at the panel's clock is unknown
	status.Progress.HasElapsed = false
	watch.update(&status)

	status.Progress.HasElapsed, status.StartedAt = true, ""
	watch.update(&status)

	if len(got) != 4 || !got[0].Equal(time.Date(2026, 1, 15, 10, 1, 42, 0, time.UTC)) ||
		!got[1].Equal(time.Date(2026, 1, 15, 9, 58, 0, 0, time.UTC)) || !got[2].IsZero() || !got[3].IsZero() {
		t.Errorf("expected the panel's clock from started_at + elapsed_seconds, zero when unknown; got %v", got)
	}
}

func TestDeployWaitTimeoutError(t *testing.T) {
	err := deployWaitTimeoutError(fakeStartedDeploy())

	expected := "timeout waiting deploy to finish: this only stopped waiting; the deploy may still be running on Kool.dev Cloud, and was neither cancelled nor reported as failed. Its logs page shows how it ends.\n" +
		"Logs available at: https://kool.dev/deploys/44417"
	if err.Error() != expected {
		t.Errorf("unexpected timeout error\n--- expected\n%s\n--- got\n%s", expected, err.Error())
	}
}

func TestDeployProgressFormats(t *testing.T) {
	for seconds, expected := range map[int]string{0: "0s", 45: "45s", 60: "1m", 74: "1m14s", 100: "1m40s", 240: "4m", 3720: "1h02m"} {
		if got := duration(seconds); got != expected {
			t.Errorf("duration(%d): expected %q; got %q", seconds, expected, got)
		}
	}

	for d, expected := range map[time.Duration]string{0: "0:00", 52 * time.Second: "0:52", 278 * time.Second: "4:38", 3723 * time.Second: "1:02:03", -time.Second: "0:00"} {
		if got := clock(d); got != expected {
			t.Errorf("clock(%s): expected %q; got %q", d, expected, got)
		}
	}

	for label, expected := range map[string]string{"Rolling out": "rolling out", "API check": "API check", "X": "x"} {
		if got := lowerFirst(label); got != expected {
			t.Errorf("lowerFirst(%q): expected %q; got %q", label, expected, got)
		}
	}

	// a step the CLI does not know, without a label
	if got := stepPhrase(&api.DeployProgress{Step: "warm_up"}); got != "warm up" {
		t.Errorf("unexpected step phrase %q", got)
	}

	// panel text is made a single line
	if got := panelText("one\ntwo\t three"); got != "one two three" {
		t.Errorf("unexpected panel text %q", got)
	}

	if got := waitingText("", deployStart); got != "Waiting: Kool keeps trying. Ctrl-C is safe: the deploy continues without you." {
		t.Errorf("unexpected waiting text without a deadline %q", got)
	}

	if got := waitingText(deployDeadline, deployStart.Add(12*time.Minute)); !strings.Contains(got, "10:12 UTC (less than a minute left).") {
		t.Errorf("unexpected waiting text close to the deadline %q", got)
	}
}

func TestSpinnerLine(t *testing.T) {
	s := spinner.New(spinner.CharSets[21], time.Hour)

	// a spinner that does not spin (no terminal) has no live line
	if live := newSpinnerLine(s, "Waiting deploy to finish...", &bytes.Buffer{}); live != nil {
		t.Errorf("expected no live line without a spinning spinner; got %#v", live)
	}

	var (
		out   bytes.Buffer
		width = 80
		live  = &spinnerLine{s, "Waiting deploy to finish...", &out, func() int { return width }}
	)

	// the spinner measures its line in bytes, against the terminal width
	fitsOneRow := func() {
		t.Helper()
		if line := "\r" + " " + "⠼" + s.Suffix; len(line) >= width {
			t.Errorf("expected the spinner line within %d bytes; got %d: %q", width, len(line), line)
		}
	}

	live.SetText("")
	if s.Suffix != " Waiting deploy to finish..." {
		t.Errorf("unexpected spinner suffix %q", s.Suffix)
	}

	live.SetText("rolling out | app 1/2 ready | 0:52")
	if s.Suffix != " Waiting deploy to finish... rolling out | app 1/2 ready | 0:52" {
		t.Errorf("unexpected spinner suffix %q", s.Suffix)
	}
	fitsOneRow()

	// the label goes first when both do not fit
	live.SetText("rolling out | app 1/2 ready | worker 1/1 | queue 0/1 | 0:52")
	if s.Suffix != " rolling out | app 1/2 ready | worker 1/1 | queue 0/1 | 0:52" {
		t.Errorf("unexpected spinner suffix %q", s.Suffix)
	}
	fitsOneRow()

	// then the text is cut, on a character boundary
	for _, width = range []int{80, 40, 24} {
		live.SetText(strings.Repeat("ação ", 30))
		fitsOneRow()
		if !strings.HasSuffix(s.Suffix, "...") || !utf8.ValidString(s.Suffix) {
			t.Errorf("expected the text cut with ...; got %q", s.Suffix)
		}
	}

	width = 8
	live.SetText("rolling out")
	if s.Suffix != " " {
		t.Errorf("expected nothing on a terminal too narrow; got %q", s.Suffix)
	}

	var printed bool
	live.Above(func() { printed = true })
	if !printed || out.Len() != 0 {
		t.Errorf("expected lines printed as they are while the spinner is stopped; got %q", out.String())
	}
}

// with --output json a block goes to a single stream
func TestDeployWatchBlockInOneStream(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")

	var stdout, stderr bytes.Buffer
	sh := shell.NewShell()
	sh.SetOutStream(&stdout)
	sh.SetErrStream(&stderr)

	watch := newDeployWatch(sh, func() time.Time { return deployStart.Add(204 * time.Second) }, nil)
	watch.lastStatus, watch.lastStep = "deploying", "rollout"
	watch.update(&api.DeployStatusResponse{Status: "deploying", Progress: deploying("rollout", "Rolling out", "stalled", nil, clusterStall(34, "")).Progress})

	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "STUCK") || !strings.Contains(stderr.String(), "Fix:") {
		t.Errorf("expected the whole stall block on one stream\n--- stdout\n%s\n--- stderr\n%s", stdout.String(), stderr.String())
	}
}

// with --output json status lines are diagnostics: stdout keeps the JSON
// result only
func TestDeployWatchJSONStatusLinesOnStderr(t *testing.T) {
	t.Setenv("KOOL_OUTPUT", "json")

	var stdout, stderr bytes.Buffer
	sh := shell.NewShell()
	sh.SetOutStream(&stdout)
	sh.SetErrStream(&stderr)

	watch := newDeployWatch(sh, func() time.Time { return deployStart.Add(10 * time.Second) }, nil)
	watch.update(&api.DeployStatusResponse{Status: "deploying"})

	if stdout.Len() != 0 || !strings.Contains(stderr.String(), "  > deploy: deploying") {
		t.Errorf("expected the status line on stderr only\n--- stdout\n%s\n--- stderr\n%s", stdout.String(), stderr.String())
	}
}

// the shapes the panel sends: no pods while the cluster API is silent, no
// fix once a stall ended, no progress at all for start/stop deploys
func TestDeployWaitPanelShapes(t *testing.T) {
	appStall := &api.DeployStall{Since: "2026-01-15T10:00:11Z", Seconds: 229, Reason: "rollout_no_progress", Side: "app", Message: "Pods are not becoming ready."}
	ended := clusterStall(60, "2026-01-15T10:01:30Z")

	if ended.Action != nil || ended.FixCommand != "" {
		t.Fatalf("expected the fixture of an ended stall without a fix; got %+v", ended)
	}

	live := &recordedLiveLine{}
	output, err := watchDeploy(t, []statusAt{
		{at: 1 * time.Second, until: 30 * time.Second, status: deploying("rollout", "Rolling out", "stalled", nil, clusterStall(1, ""))},
		{at: 32 * time.Second, until: 40 * time.Second, status: deploying("rollout", "Rolling out", "recovering", nil, ended)},
		{at: 42 * time.Second, until: 50 * time.Second, status: deploying("rollout", "Rolling out", "stalled", nil, appStall)},
		{at: 52 * time.Second, status: api.DeployStatusResponse{ID: 44417, Status: "success"}},
	}, live)

	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	for _, expected := range []string{
		"  ✓ 0:32 the cluster is answering again (stuck for 1m)\n",
		"  ! 0:42 no progress for 3m49s: Pods are not becoming ready.\n      See: kool cloud logs SERVICE\n",
	} {
		if !strings.Contains(output, expected) {
			t.Errorf("expected %q in\n%s", expected, output)
		}
	}

	for _, text := range live.texts {
		if strings.Contains(text, "| |") || strings.Contains(text, "ready") {
			t.Errorf("expected no pods in the spinner line without pods; got %q", text)
		}
	}

	if got := live.texts[len(live.texts)-1]; got != "stuck 3m57s | no rollout progress | 0:50" {
		t.Errorf("unexpected spinner line %q", got)
	}

	// a start or stop deploy reports no progress: plain status lines only
	output, err = watchDeploy(t, []statusAt{
		{at: 0, until: 90 * time.Second, status: api.DeployStatusResponse{ID: 44417, Type: "start", Status: "deploying"}},
		{at: 92 * time.Second, status: api.DeployStatusResponse{ID: 44417, Type: "start", Status: "success"}},
	}, nil)

	if err != nil || !strings.HasPrefix(output, "  > deploy: deploying\n  > deploy: success\nDeploy finished: app\n") {
		t.Errorf("unexpected output without progress: %v\n%s", err, output)
	}
}
