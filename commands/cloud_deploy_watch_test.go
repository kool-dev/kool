package commands

import (
	"context"
	"encoding/json"
	"errors"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud"
	"kool-dev/kool/services/cloud/api"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeWatchSyncer records the watch block a deploy sent
type fakeWatchSyncer struct {
	answer *api.WatchConfigSync
	err    error

	called  int
	domain  string
	config  map[string]any
	gotNull bool
	// timeout is how long the call may take
	timeout time.Duration
	// hang, when set, runs during a call that never answers
	hang func()
}

func (f *fakeWatchSyncer) SyncEnvironmentConfig(ctx context.Context, domain string, config map[string]any) (*api.WatchConfigSync, error) {
	f.called++
	if deadline, ok := ctx.Deadline(); ok {
		f.timeout = time.Until(deadline)
	}
	if f.hang != nil {
		f.hang()
		<-ctx.Done()
		return nil, ctx.Err()
	}
	f.domain, f.config, f.gotNull = domain, config, config == nil
	return f.answer, f.err
}

// deployWithWatch is a deploy of app.acme.com whose kool.cloud.yml has
// the watch block yml (none when empty)
func deployWithWatch(t *testing.T, yml string, syncer *fakeWatchSyncer) (*KoolDeploy, *shell.FakeShell) {
	t.Helper()

	deploy := fakeKoolDeploy("")
	deploy.env.Set("KOOL_DEPLOY_DOMAIN", "app.acme.com")
	deploy.cloudConfig = &cloud.DeployConfig{Cloud: &cloud.CloudConfig{}}
	if yml != "" {
		watch, err := cloud.ParseWatchConfig("kool.cloud.yml", []byte(yml))
		if err != nil {
			t.Fatal(err)
		}
		deploy.cloudConfig.Watch = watch
	}
	deploy.watchSync = syncer

	return deploy, deploy.shell.(*shell.FakeShell)
}

func TestDeploySyncsTheWatchBlock(t *testing.T) {
	syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{Site: &api.WatchSite{ID: 12, URL: "https://app.acme.com/"}}}
	deploy, sh := deployWithWatch(t, "watch:\n  path: /health\n  expect: 200\n  dns: [A]\n", syncer)

	result := deploy.syncWatch(nil)

	payload, _ := json.Marshal(syncer.config)
	if syncer.called != 1 || syncer.domain != "app.acme.com" || string(payload) != `{"dns":["A"],"expected":[200],"path":"/health"}` {
		t.Errorf("unexpected sync: %d calls to %q with %s", syncer.called, syncer.domain, payload)
	}
	if result == nil || result.Status != "watching" || result.SiteID != 12 {
		t.Errorf("unexpected result %+v", result)
	}
	if !strings.Contains(strings.Join(sh.OutLines, "\n"), "Kool Watch: watching https://app.acme.com/") {
		t.Errorf("expected the watching line, got %v", sh.OutLines)
	}
}

func TestDeploySyncsWatchTrueAsDefaults(t *testing.T) {
	syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{}}
	deploy, _ := deployWithWatch(t, "watch: true\n", syncer)

	deploy.syncWatch(nil)

	if syncer.gotNull || len(syncer.config) != 0 {
		t.Errorf("watch: true is an empty block, not null; got %v (null %v)", syncer.config, syncer.gotNull)
	}
}

func TestDeployWithoutAWatchBlockSendsNullQuietly(t *testing.T) {
	for name, syncer := range map[string]*fakeWatchSyncer{
		"paused or nothing to do": {answer: &api.WatchConfigSync{}},
		"watch off for the team":  {err: &api.ErrAPI{Status: 404, Code: "watch_unavailable"}},
		"an older Kool.dev Cloud": {err: &api.ErrAPI{Status: 404, Message: "The route api/watch/environments/app.acme.com/config could not be found."}},
		"Kool.dev Cloud failing":  {err: &api.ErrAPI{Status: 500, Message: "Server Error"}},
		"no network":              {err: errors.New("dial tcp: connection refused")},
	} {
		deploy, sh := deployWithWatch(t, "", syncer)

		result := deploy.syncWatch(nil)

		if syncer.called != 1 || !syncer.gotNull {
			t.Errorf("%s: expected null sent once, got %d calls (null %v)", name, syncer.called, syncer.gotNull)
		}
		if result != nil || len(sh.OutLines)+len(sh.WarningLines)+len(sh.InfoLines) != 0 {
			t.Errorf("%s: a deploy with no block says nothing about Kool Watch; got %+v %v %v %v", name, result, sh.OutLines, sh.WarningLines, sh.InfoLines)
		}
	}
}

func TestDeployWatchPlanLimitIsAWarning(t *testing.T) {
	limit := &api.WatchPlanLimit{Code: "plan_limit", Message: "The free plan covers 2 sites.", NextPlan: &api.WatchNextPlan{Name: "watch.10", Sites: 10, PriceUSD: 5}, UpgradeURL: "https://kool.dev/watch?upgrade=1"}

	for name, syncer := range map[string]*fakeWatchSyncer{
		"the warning of a 200": {answer: &api.WatchConfigSync{Warning: limit}},
		"a 402":                {err: &api.ErrAPI{Status: 402, Code: "plan_limit", Message: limit.Message, NextPlan: limit.NextPlan, UpgradeURL: limit.UpgradeURL}},
	} {
		deploy, sh := deployWithWatch(t, "watch: true\n", syncer)

		result := deploy.syncWatch(nil)

		if result == nil || result.Status != "plan_limit" || result.UpgradeURL != limit.UpgradeURL {
			t.Errorf("%s: unexpected result %+v", name, result)
		}
		warning := strings.Join(sh.WarningLines, "\n")
		for _, want := range []string{"The free plan covers 2 sites. app.acme.com is not watched.", "a person on your team", "https://kool.dev/watch?upgrade=1"} {
			if !strings.Contains(warning, want) {
				t.Errorf("%s: expected %q in the warning %q", name, want, warning)
			}
		}
	}
}

func TestDeployWatchProblemsAreOneLine(t *testing.T) {
	for name, tc := range map[string]struct {
		err    error
		status string
		info   string
	}{
		"watch off for the team":  {&api.ErrAPI{Status: 404, Code: "watch_unavailable"}, "unavailable", "Kool Watch isn't available for this team"},
		"an older Kool.dev Cloud": {&api.ErrAPI{Status: 404, Message: "The route could not be found."}, "unsupported", "doesn't support Kool Watch yet"},
		"Kool.dev Cloud failing":  {&api.ErrAPI{Status: 500, Message: "Server Error"}, "error", ""},
		"no network":              {errors.New("dial tcp: connection refused"), "error", ""},
	} {
		deploy, sh := deployWithWatch(t, "watch:\n  slow_ms: 900\n", &fakeWatchSyncer{err: tc.err})

		result := deploy.syncWatch(nil)

		if result == nil || result.Status != tc.status {
			t.Errorf("%s: unexpected result %+v", name, result)
		}
		lines := append(append([]string{}, sh.InfoLines...), sh.WarningLines...)
		if len(lines) != 1 || strings.Contains(lines[0], "\n") {
			t.Errorf("%s: expected one line, got %q", name, lines)
		}
		if tc.info != "" && !strings.Contains(strings.Join(sh.InfoLines, ""), tc.info) {
			t.Errorf("%s: expected the note %q, got %v", name, tc.info, sh.InfoLines)
		}
		if tc.info == "" && !strings.Contains(strings.Join(sh.WarningLines, ""), "The deploy is done") {
			t.Errorf("%s: expected the warning, got %v", name, sh.WarningLines)
		}
	}
}

func TestDeployWatchSkippedWithoutAConfigOrDomain(t *testing.T) {
	syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{}}
	deploy, _ := deployWithWatch(t, "watch: true\n", syncer)
	deploy.env.Set("KOOL_DEPLOY_DOMAIN", "")

	if deploy.syncWatch(nil) != nil || syncer.called != 0 {
		t.Error("no domain, no sync")
	}

	deploy, _ = deployWithWatch(t, "watch: true\n", syncer)
	deploy.cloudConfig = nil
	if deploy.syncWatch(nil) != nil || syncer.called != 0 {
		t.Error("no config, no sync")
	}
}

func TestSuccessfulDeployNeverFailsOnWatch(t *testing.T) {
	deploy, sh := deployWithWatch(t, "watch: true\n", &fakeWatchSyncer{err: &api.ErrAPI{Status: 500, Message: "Server Error"}})
	sh.MockIsJSONOutput = true

	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}

	if err := deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		t.Fatalf("a live deploy succeeds whatever Kool Watch says, got %v", err)
	}

	var result struct {
		Status string           `json:"status"`
		Watch  *watchSyncResult `json:"watch"`
	}
	assertOneJSONObject(t, sh.OutLines, &result)
	if result.Status != "success" || result.Watch == nil || result.Watch.Status != "error" {
		t.Errorf("expected the watch outcome in the JSON result, got %+v", result)
	}
}

func TestSuccessfulDeployJSONLeavesWatchOutWithoutABlock(t *testing.T) {
	deploy, sh := deployWithWatch(t, "", &fakeWatchSyncer{answer: &api.WatchConfigSync{}})
	sh.MockIsJSONOutput = true

	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}

	if err := deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		t.Fatal(err)
	}

	if len(sh.OutLines) != 1 || strings.Contains(sh.OutLines[0], `"watch"`) {
		t.Errorf("expected no watch field, got %v", sh.OutLines)
	}
}

func TestFailedDeployDoesNotSyncWatch(t *testing.T) {
	syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{}}
	deploy, _ := deployWithWatch(t, "watch: true\n", syncer)

	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "failed", Error: "pods not ready"}}

	if err := deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err == nil {
		t.Fatal("expected the deploy to fail")
	}
	if syncer.called != 0 {
		t.Error("only a successful deploy applies the watch block")
	}
}

func TestDeployPrintsTheWatchNote(t *testing.T) {
	paused := &api.WatchSite{ID: 12, URL: "https://app.acme.com/", Status: "paused"}
	for name, tc := range map[string]struct {
		yml    string
		result *watchSyncResult
	}{
		"with a block":    {"watch: true\n", &watchSyncResult{Status: "paused", SiteID: 12, URL: "https://app.acme.com/", Message: "Paused by a person: kool.cloud.yml does not resume it."}},
		"without a block": {"", nil},
	} {
		syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{Site: paused, Note: "Paused by a person:\nkool.cloud.yml does not resume it."}}
		deploy, sh := deployWithWatch(t, tc.yml, syncer)

		result := deploy.syncWatch(nil)

		if len(sh.InfoLines) != 1 || sh.InfoLines[0] != "Kool Watch: Paused by a person: kool.cloud.yml does not resume it." {
			t.Errorf("%s: expected the note on one line, got %q", name, sh.InfoLines)
		}
		if len(sh.WarningLines) != 0 || len(sh.OutLines) != 0 {
			t.Errorf("%s: expected only the note, got %v %v", name, sh.WarningLines, sh.OutLines)
		}
		if (result == nil) != (tc.result == nil) || result != nil && *result != *tc.result {
			t.Errorf("%s: unexpected result %+v", name, result)
		}
	}

	// with the deploy: it still succeeds, and the JSON result carries it
	deploy, sh := deployWithWatch(t, "watch: true\n", &fakeWatchSyncer{answer: &api.WatchConfigSync{Site: paused, Note: "Paused by a person."}})
	sh.MockIsJSONOutput = true
	finishes := make(chan deployWaitResult, 1)
	finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}
	if err := deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), make(chan os.Signal), func(bool) {}); err != nil {
		t.Fatalf("a note never fails a deploy, got %v", err)
	}
	var out struct {
		Watch *watchSyncResult `json:"watch"`
	}
	assertOneJSONObject(t, sh.OutLines, &out)
	if out.Watch == nil || out.Watch.Status != "paused" || out.Watch.Message != "Paused by a person." {
		t.Errorf("expected the note in the JSON result, got %+v", out.Watch)
	}
}

func TestDeployTellsTheChecksArePaused(t *testing.T) {
	paused := &api.WatchChecksPaused{Code: "something_new", Message: "Not checked now."}
	deploy, sh := deployWithWatch(t, "watch: true\n", &fakeWatchSyncer{answer: &api.WatchConfigSync{Site: &api.WatchSite{ID: 12, URL: "https://app.acme.com/", Status: "active", ChecksPaused: paused}}})

	result := deploy.syncWatch(nil)

	if result == nil || result.Status != "watching" || result.ChecksPaused != paused {
		t.Errorf("unexpected result %+v", result)
	}
	if out := strings.Join(sh.OutLines, "\n"); !strings.Contains(out, "Kool Watch: https://app.acme.com/: Not checked now.") || strings.Contains(out, "watching") {
		t.Errorf("expected the reason, got %q", out)
	}
}

func TestDeployWaitsLessOnWatchWithoutABlock(t *testing.T) {
	for yml, limit := range map[string]time.Duration{"": 5 * time.Second, "watch: true\n": 20 * time.Second} {
		syncer := &fakeWatchSyncer{answer: &api.WatchConfigSync{}}
		deploy, _ := deployWithWatch(t, yml, syncer)

		deploy.syncWatch(nil)

		if syncer.timeout > limit || syncer.timeout < limit-2*time.Second {
			t.Errorf("block %q: expected a wait of up to %s, got %s", yml, limit, syncer.timeout)
		}
	}
}

func TestInterruptEndsTheWatchWaitOfALiveDeploy(t *testing.T) {
	for _, sig := range []os.Signal{os.Interrupt, syscall.SIGTERM} {
		for yml, warnings := range map[string]int{"": 0, "watch: true\n": 1} {
			interrupted := make(chan os.Signal, 1)
			syncer := &fakeWatchSyncer{hang: func() { interrupted <- sig }}
			deploy, sh := deployWithWatch(t, yml, syncer)
			sh.MockIsJSONOutput = true

			finishes := make(chan deployWaitResult, 1)
			finishes <- deployWaitResult{status: &api.DeployStatusResponse{Status: "success"}}

			started := time.Now()
			if err := deploy.waitDeploy(fakeStartedDeploy(), finishes, make(chan time.Time), interrupted, func(bool) {}); err != nil {
				t.Errorf("%s, block %q: the deploy is live, expected no error, got %v", sig, yml, err)
			}
			if waited := time.Since(started); waited > 3*time.Second {
				t.Errorf("%s, block %q: expected the wait ended at once, took %s", sig, yml, waited)
			}

			var result struct {
				Status string           `json:"status"`
				Watch  *watchSyncResult `json:"watch"`
			}
			assertOneJSONObject(t, sh.OutLines, &result)
			if result.Status != "success" || (result.Watch != nil) != (yml != "") {
				t.Errorf("%s, block %q: unexpected result %+v", sig, yml, result)
			}
			if result.Watch != nil && (result.Watch.Status != "error" || result.Watch.Message != "interrupted") {
				t.Errorf("%s: expected the block told as not applied, got %+v", sig, result.Watch)
			}
			if len(sh.WarningLines) != warnings {
				t.Errorf("%s, block %q: expected %d warnings, got %v", sig, yml, warnings, sh.WarningLines)
			}
		}
	}
}
