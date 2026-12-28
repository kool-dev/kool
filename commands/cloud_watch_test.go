package commands

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/spf13/cobra"
)

// fakeWatchAPI is a Kool Watch that records what it was asked
type fakeWatchAPI struct {
	sites     *api.WatchSites
	sitesRaw  json.RawMessage
	sitesErr  error
	answer    *api.WatchSiteAnswer
	answerRaw json.RawMessage
	enableErr error
	resumeErr error
	incidents *api.WatchIncidents
	incident  *api.WatchIncidentAnswer
	err       error

	calls    []string
	enabled  []api.WatchEnableRequest
	updated  []api.WatchUpdateRequest
	filters  []api.WatchIncidentsQuery
	envAsked []string
}

func (f *fakeWatchAPI) Sites(_ context.Context, environment string) (*api.WatchSites, json.RawMessage, error) {
	f.calls = append(f.calls, "sites")
	f.envAsked = append(f.envAsked, environment)
	return f.sites, f.sitesRaw, f.sitesErr
}

func (f *fakeWatchAPI) Enable(_ context.Context, request api.WatchEnableRequest) (*api.WatchSiteAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "enable")
	f.enabled = append(f.enabled, request)
	return f.answer, f.answerRaw, f.enableErr
}

func (f *fakeWatchAPI) Update(_ context.Context, id int64, request api.WatchUpdateRequest) (*api.WatchSiteAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "update "+itoa(id))
	f.updated = append(f.updated, request)
	return f.answer, f.answerRaw, f.err
}

func (f *fakeWatchAPI) Pause(_ context.Context, id int64) (*api.WatchSiteAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "pause "+itoa(id))
	return f.answer, f.answerRaw, f.err
}

func (f *fakeWatchAPI) Resume(_ context.Context, id int64) (*api.WatchSiteAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "resume "+itoa(id))
	if f.resumeErr != nil {
		return nil, nil, f.resumeErr
	}
	return f.answer, f.answerRaw, f.err
}

func (f *fakeWatchAPI) Incidents(_ context.Context, filter api.WatchIncidentsQuery) (*api.WatchIncidents, json.RawMessage, error) {
	f.calls = append(f.calls, "incidents")
	f.filters = append(f.filters, filter)
	return f.incidents, json.RawMessage(`{"incidents":[]}`), f.err
}

func (f *fakeWatchAPI) Incident(_ context.Context, id int64) (*api.WatchIncidentAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "incident "+itoa(id))
	return f.incident, json.RawMessage(`{"incident":{"id":481}}`), f.err
}

func (f *fakeWatchAPI) Ack(_ context.Context, id int64) (*api.WatchIncidentAnswer, json.RawMessage, error) {
	f.calls = append(f.calls, "ack "+itoa(id))
	return f.incident, json.RawMessage(`{"incident":{"id":481}}`), f.err
}

func itoa(id int64) string {
	b, _ := json.Marshal(id)
	return string(b)
}

func strp(s string) *string { return &s }
func intp(n int) *int       { return &n }

func testWatchSites() *api.WatchSites {
	uptime := 99.95
	return &api.WatchSites{
		Plan: &api.WatchPlan{Name: "free", Limit: 2, Used: 2},
		Sites: []api.WatchSite{
			{ID: 12, Name: "app.acme.com", URL: "https://app.acme.com/", Kind: "kool", Environment: strp("app.acme.com"), Status: "active", LastStatus: "up", Uptime30d: &uptime, MedianMS: intp(212), CertDaysLeft: intp(52), DNSState: "ok", Source: "kool.cloud.yml"},
			{ID: 13, Name: "www.example.com", URL: "https://www.example.com/", Kind: "external", Status: "paused", LastStatus: "down", DNSState: "unknown", Source: "api"},
		},
	}
}

// fakeWatch is a kool cloud watch command running action against fake,
// with the environment domain set
func fakeWatch(fake *fakeWatchAPI, domain string, action func(*KoolCloudWatch, []string) error) (*KoolCloudWatch, *shell.FakeShell, *shell.FakeTableWriter) {
	sh, table := &shell.FakeShell{}, &shell.FakeTableWriter{}
	env := environment.NewFakeEnvStorage()
	if domain != "" {
		env.Set("KOOL_DEPLOY_DOMAIN", domain)
	}
	return &KoolCloudWatch{DefaultKoolService{sh}, &KoolCloudWatchFlags{changed: map[string]bool{}, Limit: 20}, env, fake, table, action}, sh, table
}

func TestCloudWatchStatusTable(t *testing.T) {
	fake := &fakeWatchAPI{sites: testWatchSites()}
	cmd, sh, table := fakeWatch(fake, "", (*KoolCloudWatch).status)

	if err := cmd.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.envAsked) != 1 || fake.envAsked[0] != "" {
		t.Errorf("expected the team's sites with no environment, got %v", fake.envAsked)
	}

	if len(sh.OutLines) != 1 || sh.OutLines[0] != "Kool Watch plan: free, 2 of 2 sites watched" {
		t.Errorf("expected the plan line first, got %v", sh.OutLines)
	}

	expected := "Site | Status | Uptime 30d | Median | DNS | Cert | ID\n" +
		"app.acme.com | up | 99.95% | 212 ms | ok | 52 days | 12\n" +
		"www.example.com | paused | - | - | unknown | - | 13\n"
	if table.TableOut != expected {
		t.Errorf("unexpected table:\n%s", table.TableOut)
	}
	if strings.Contains(table.TableOut, "\x1b[") {
		t.Error("no escape codes off a terminal")
	}
}

func TestCloudWatchStatusScopedToTheEnvironment(t *testing.T) {
	fake := &fakeWatchAPI{sites: &api.WatchSites{Plan: &api.WatchPlan{Name: "free", Limit: 2}}}
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).status)

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}

	if fake.envAsked[0] != "app.acme.com" {
		t.Errorf("expected the environment's sites, got %v", fake.envAsked)
	}
	if len(sh.OutLines) != 2 || !strings.Contains(sh.OutLines[1], "app.acme.com is not watched") || !strings.Contains(sh.OutLines[1], "kool cloud watch enable --domain app.acme.com") {
		t.Errorf("expected the not-watched line, got %v", sh.OutLines)
	}

	// --all: the team's, even with an environment set
	cmd.Flags.All = true
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if fake.envAsked[1] != "" {
		t.Errorf("expected --all to list the team's sites, got %v", fake.envAsked)
	}
}

func TestCloudWatchStatusJSON(t *testing.T) {
	fake := &fakeWatchAPI{sites: testWatchSites(), sitesRaw: json.RawMessage(`{"plan":{"name":"free"},"sites":[{"id":12,"extra":"kept"}]}`)}
	cmd, sh, table := fakeWatch(fake, "", (*KoolCloudWatch).status)
	sh.MockIsJSONOutput = true

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}

	assertOneJSONObject(t, sh.OutLines, nil)
	if !strings.Contains(sh.OutLines[0], `"extra":"kept"`) || table.CalledRender {
		t.Errorf("expected the raw answer only, got %v", sh.OutLines)
	}
}

func TestCloudWatchEnableTheEnvironment(t *testing.T) {
	fake := &fakeWatchAPI{answer: &api.WatchSiteAnswer{Site: &testWatchSites().Sites[0], Plan: &api.WatchPlan{Name: "free", Limit: 2, Used: 1}}}
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)
	cmd.Flags.Path, cmd.Flags.Expect, cmd.Flags.Contains, cmd.Flags.SlowMS, cmd.Flags.DNS = "/health", []int{200, 301}, "ok", 1500, []string{"a", "mx"}
	cmd.Flags.changed = map[string]bool{"path": true, "expect": true, "contains": true, "slow-ms": true, "dns": true}

	if err := cmd.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	request := fake.enabled[0]
	if request.Environment != "app.acme.com" || request.URL != "" {
		t.Errorf("expected the environment watched, got %+v", request)
	}
	settings, _ := json.Marshal(request.Settings)
	if string(settings) != `{"contains":"ok","dns_record_types":["A","MX"],"expected_codes":[200,301],"path":"/health","slow_ms":1500}` {
		t.Errorf("unexpected settings %s", settings)
	}

	if len(sh.SuccessLines) != 1 || !strings.Contains(sh.SuccessLines[0], "Watching app.acme.com") {
		t.Errorf("expected the watching line, got %v", sh.SuccessLines)
	}
	if !strings.Contains(strings.Join(sh.OutLines, "\n"), "free, 1 of 2 sites watched") {
		t.Errorf("expected the plan line, got %v", sh.OutLines)
	}
}

func TestCloudWatchEnableAURL(t *testing.T) {
	fake := &fakeWatchAPI{answer: &api.WatchSiteAnswer{Site: &api.WatchSite{ID: 14, Name: "example.com", URL: "https://example.com/"}}}
	cmd, _, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)

	if err := cmd.Execute([]string{"https://example.com"}); err != nil {
		t.Fatal(err)
	}

	if request := fake.enabled[0]; request.URL != "https://example.com" || request.Environment != "" || request.Settings != nil {
		t.Errorf("expected only the URL sent, got %+v", request)
	}
}

func TestCloudWatchEnableNeedsSomethingToWatch(t *testing.T) {
	fake := &fakeWatchAPI{}
	cmd, _, _ := fakeWatch(fake, "", (*KoolCloudWatch).enable)

	if err := cmd.Execute(nil); err == nil || !strings.Contains(err.Error(), "pass the URL to watch, or --domain") {
		t.Errorf("expected the missing-target error, got %v", err)
	}
	if len(fake.calls) != 0 {
		t.Errorf("expected no call, got %v", fake.calls)
	}
}

func TestCloudWatchEnableRefusesBadFlags(t *testing.T) {
	for flag, set := range map[string]func(*KoolCloudWatchFlags){
		"--path":        func(f *KoolCloudWatchFlags) { f.Path = "health" },
		"--expect":      func(f *KoolCloudWatchFlags) { f.Expect = []int{700} },
		"--slow-ms":     func(f *KoolCloudWatchFlags) { f.SlowMS = 10 },
		"--alert-delay": func(f *KoolCloudWatchFlags) { f.AlertDelay = 90 },
		"--dns":         func(f *KoolCloudWatchFlags) { f.DNS = []string{"SRV"} },
	} {
		fake := &fakeWatchAPI{}
		cmd, _, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)
		set(cmd.Flags)
		cmd.Flags.changed = map[string]bool{strings.TrimPrefix(flag, "--"): true}

		if err := cmd.Execute(nil); err == nil || !strings.HasPrefix(err.Error(), flag) {
			t.Errorf("%s: expected it refused, got %v", flag, err)
		}
		if len(fake.calls) != 0 {
			t.Errorf("%s: expected no call, got %v", flag, fake.calls)
		}
	}
}

func TestCloudWatchRangeFlagsMatchThePanel(t *testing.T) {
	for _, tc := range []struct {
		flag       string
		slow, wait int
		ok         bool
	}{
		{"slow-ms", 99, 0, false}, {"slow-ms", 100, 0, true}, {"slow-ms", 30000, 0, true}, {"slow-ms", 30001, 0, false},
		{"alert-delay", 0, -1, false}, {"alert-delay", 0, 0, true}, {"alert-delay", 0, 60, true}, {"alert-delay", 0, 61, false},
	} {
		cmd, _, _ := fakeWatch(&fakeWatchAPI{}, "app.acme.com", (*KoolCloudWatch).enable)
		cmd.Flags.SlowMS, cmd.Flags.AlertDelay = tc.slow, tc.wait
		cmd.Flags.changed = map[string]bool{tc.flag: true}

		settings, err := cmd.settings()
		if tc.ok != (err == nil) {
			t.Errorf("--%s %d/%d: ok %v, got %v", tc.flag, tc.slow, tc.wait, tc.ok, err)
		}
		if tc.ok && len(settings) != 1 {
			t.Errorf("--%s: expected one setting, got %v", tc.flag, settings)
		}
	}
}

func testPlanLimitError() *api.ErrAPI {
	return &api.ErrAPI{
		Status: 402, Code: "plan_limit", Message: "The free plan covers 2 sites.",
		Plan:       &api.WatchPlan{Name: "free", Limit: 2, Used: 2},
		NextPlan:   &api.WatchNextPlan{Name: "watch.10", Sites: 10, PriceUSD: 5},
		UpgradeURL: "https://kool.dev/watch?upgrade=1",
	}
}

func TestCloudWatchEnablePlanLimit(t *testing.T) {
	fake := &fakeWatchAPI{enableErr: testPlanLimitError()}
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)

	err := cmd.Execute(nil)

	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Code != "plan_limit" {
		t.Fatalf("expected the plan-limit error, got %v", err)
	}
	for _, want := range []string{"a person on your team", "watch.10 covers 10 sites for $5 a month", "https://kool.dev/watch?upgrade=1"} {
		if !strings.Contains(apiErr.Hint, want) {
			t.Errorf("expected %q in the hint %q", want, apiErr.Hint)
		}
	}
	if len(sh.SuccessLines) != 0 {
		t.Errorf("nothing was watched, got %v", sh.SuccessLines)
	}
}

func TestCloudWatchEnableResumesAPausedSite(t *testing.T) {
	paused := testWatchSites().Sites[1]
	fake := &fakeWatchAPI{
		enableErr: &api.ErrAPI{Status: 409, Code: "already_watched", Message: "Already watched.", Site: &paused},
		answer:    &api.WatchSiteAnswer{Site: &paused, Plan: &api.WatchPlan{Name: "free", Limit: 2, Used: 2}},
		answerRaw: json.RawMessage(`{"site":{"id":13},"plan":{"name":"free"}}`),
	}
	cmd, sh, _ := fakeWatch(fake, "", (*KoolCloudWatch).enable)
	cmd.Flags.Path, cmd.Flags.changed = "/up", map[string]bool{"path": true}

	if err := cmd.Execute([]string{"https://www.example.com"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if strings.Join(fake.calls, ",") != "enable,resume 13,update 13" {
		t.Errorf("expected enable, resume, then the checks updated; got %v", fake.calls)
	}
	if !strings.Contains(sh.SuccessLines[0], "again (it was paused)") {
		t.Errorf("expected the resumed line, got %v", sh.SuccessLines)
	}

	// --json says what happened
	fake.calls = nil
	cmd, sh, _ = fakeWatch(fake, "", (*KoolCloudWatch).enable)
	sh.MockIsJSONOutput = true
	if err := cmd.Execute([]string{"https://www.example.com"}); err != nil {
		t.Fatal(err)
	}
	var result map[string]any
	assertOneJSONObject(t, sh.OutLines, &result)
	if result["already_watched"] != true || result["resumed"] != true || result["site"] == nil {
		t.Errorf("unexpected JSON %v", result)
	}
}

func TestCloudWatchResumePlanLimitFails(t *testing.T) {
	paused := testWatchSites().Sites[1]
	fake := &fakeWatchAPI{
		enableErr: &api.ErrAPI{Status: 409, Code: "already_watched", Site: &paused},
		resumeErr: testPlanLimitError(),
	}
	cmd, _, _ := fakeWatch(fake, "", (*KoolCloudWatch).enable)

	err := cmd.Execute([]string{"https://www.example.com"})

	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Code != "plan_limit" || !strings.Contains(apiErr.Hint, "https://kool.dev/watch?upgrade=1") {
		t.Errorf("expected the plan-limit error on resume, got %v", err)
	}
}

func TestCloudWatchDisable(t *testing.T) {
	site := testWatchSites().Sites[0]
	site.Status = "paused"
	fake := &fakeWatchAPI{sites: testWatchSites(), answer: &api.WatchSiteAnswer{Site: &site}}

	// no site named: the environment's
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).disable)
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "sites,pause 12" || fake.envAsked[0] != "app.acme.com" {
		t.Errorf("expected the environment's site paused, got %v (%v)", fake.calls, fake.envAsked)
	}
	out := strings.Join(sh.OutLines, "\n")
	if !strings.Contains(sh.SuccessLines[0], "Paused app.acme.com") || !strings.Contains(out, "kool cloud watch enable --domain app.acme.com") || !strings.Contains(out, "stays paused on the next deploys") {
		t.Errorf("unexpected output %v %v", sh.SuccessLines, sh.OutLines)
	}

	// by name, across the team
	fake.calls = nil
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).disable)
	if err := cmd.Execute([]string{"www.example.com"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "sites,pause 13" {
		t.Errorf("expected the site found by name, got %v", fake.calls)
	}

	// by id: no lookup
	fake.calls = nil
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).disable)
	if err := cmd.Execute([]string{"13"}); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "pause 13" {
		t.Errorf("expected the id used as it is, got %v", fake.calls)
	}

	// nothing to name
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).disable)
	if err := cmd.Execute(nil); err == nil || !strings.Contains(err.Error(), "name the site") {
		t.Errorf("expected the missing-site error, got %v", err)
	}

	// unknown
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).disable)
	if err := cmd.Execute([]string{"nope.example.com"}); err == nil || !strings.Contains(err.Error(), "no watched site is") {
		t.Errorf("expected the unknown-site error, got %v", err)
	}
}

func TestCloudWatchConfig(t *testing.T) {
	fake := &fakeWatchAPI{sites: testWatchSites(), answer: &api.WatchSiteAnswer{Site: &testWatchSites().Sites[0]}}
	cmd, sh, _ := fakeWatch(fake, "", (*KoolCloudWatch).config)
	cmd.Flags.Contains, cmd.Flags.AlertDelay = "", 5
	cmd.Flags.changed = map[string]bool{"contains": true, "alert-delay": true}

	if err := cmd.Execute([]string{"https://app.acme.com"}); err != nil {
		t.Fatal(err)
	}

	settings, _ := json.Marshal(fake.updated[0].Settings)
	if strings.Join(fake.calls, ",") != "sites,update 12" || string(settings) != `{"alert_delay_minutes":5,"contains":null}` {
		t.Errorf("unexpected update %v %s", fake.calls, settings)
	}
	if !strings.Contains(strings.Join(sh.OutLines, "\n"), "kool.cloud.yml") {
		t.Errorf("expected the kool.cloud.yml note, got %v", sh.OutLines)
	}

	// nothing to change
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).config)
	if err := cmd.Execute([]string{"12"}); err == nil || !strings.Contains(err.Error(), "nothing to change") {
		t.Errorf("expected the nothing-to-change error, got %v", err)
	}
}

func TestCloudWatchIncidents(t *testing.T) {
	fake := &fakeWatchAPI{incidents: &api.WatchIncidents{Incidents: []api.WatchIncident{
		{ID: 481, Site: "app.acme.com", Kind: "down", State: "open", StartedAt: strp("2026-12-24T10:00:00Z")},
		{ID: 470, Site: "app.acme.com", Kind: "cert_expiring", State: "resolved", StartedAt: strp("2026-12-20T08:30:00+00:00"), ResolvedAt: strp("2026-12-21T08:30:00Z"), AcknowledgedAt: strp("2026-12-20T09:00:00Z")},
	}}}
	cmd, _, table := fakeWatch(fake, "", (*KoolCloudWatch).incidents)
	cmd.Flags.Open = true

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}

	if filter := fake.filters[0]; filter.State != "open" || filter.Limit != 20 || filter.SiteID != 0 {
		t.Errorf("unexpected filter %+v", filter)
	}
	expected := "ID | Site | Kind | State | Started | Resolved | Acknowledged\n" +
		"481 | app.acme.com | down | open | 2026-12-24 10:00 UTC | - | -\n" +
		"470 | app.acme.com | cert_expiring | resolved | 2026-12-20 08:30 UTC | 2026-12-21 08:30 UTC | 2026-12-20 09:00 UTC\n"
	if table.TableOut != expected {
		t.Errorf("unexpected table:\n%s", table.TableOut)
	}

	// one site's, every state
	fake.sites = testWatchSites()
	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).incidents)
	cmd.Flags.Site, cmd.Flags.changed = "app.acme.com", map[string]bool{"site": true}
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if filter := fake.filters[1]; filter.State != "all" || filter.SiteID != 12 {
		t.Errorf("unexpected filter %+v", filter)
	}

	// the environment's, by default, with one set; --all every site's
	fake.calls = nil
	cmd, _, _ = fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).incidents)
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if filter := fake.filters[2]; filter.SiteID != 12 || strings.Join(fake.calls, ",") != "sites,incidents" {
		t.Errorf("expected the environment's site, got %+v (%v)", filter, fake.calls)
	}
	cmd, _, _ = fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).incidents)
	cmd.Flags.All = true
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if filter := fake.filters[3]; filter.SiteID != 0 {
		t.Errorf("expected --all to list every site's, got %+v", filter)
	}

	// --json: the answer only
	cmd, sh, table := fakeWatch(fake, "", (*KoolCloudWatch).incidents)
	sh.MockIsJSONOutput = true
	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	assertOneJSONObject(t, sh.OutLines, nil)
	if table.CalledRender {
		t.Error("no table with --json")
	}
}

func TestCloudWatchIncidentAndAck(t *testing.T) {
	fake := &fakeWatchAPI{incident: &api.WatchIncidentAnswer{Incident: &api.WatchIncident{
		ID: 481, Site: "app.acme.com", Kind: "down", State: "open", StartedAt: strp("2026-12-24T10:00:00Z"), DuringDeploy: true,
		Locations: []api.WatchIncidentLocation{{Location: "sa-east-1", Error: "connect_refused"}}, URL: "https://kool.dev/watch/incidents/481",
	}}}

	cmd, sh, _ := fakeWatch(fake, "", (*KoolCloudWatch).incident)
	if err := cmd.Execute([]string{"481"}); err != nil {
		t.Fatal(err)
	}
	out := strings.Join(sh.OutLines, "\n")
	for _, want := range []string{"Incident 481: down on app.acme.com (open)", "2026-12-24 10:00 UTC", "During deploy: yes", "sa-east-1: connect_refused", "https://kool.dev/watch/incidents/481"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	if !strings.Contains(strings.Join(sh.InfoLines, "\n"), "kool cloud watch ack 481") {
		t.Errorf("expected the ack tip, got %v", sh.InfoLines)
	}

	cmd, sh, _ = fakeWatch(fake, "", (*KoolCloudWatch).ack)
	if err := cmd.Execute([]string{"481"}); err != nil {
		t.Fatal(err)
	}
	if fake.calls[len(fake.calls)-1] != "ack 481" || !strings.Contains(sh.SuccessLines[0], "Acknowledged incident 481 (down on app.acme.com)") {
		t.Errorf("unexpected ack %v %v", fake.calls, sh.SuccessLines)
	}

	cmd, sh, _ = fakeWatch(fake, "", (*KoolCloudWatch).ack)
	sh.MockIsJSONOutput = true
	if err := cmd.Execute([]string{"481"}); err != nil {
		t.Fatal(err)
	}
	assertOneJSONObject(t, sh.OutLines, nil)

	cmd, _, _ = fakeWatch(fake, "", (*KoolCloudWatch).ack)
	if err := cmd.Execute([]string{"x"}); err == nil || !strings.Contains(err.Error(), "the id of an incident") {
		t.Errorf("expected the bad-id error, got %v", err)
	}
}

func TestSiteMatches(t *testing.T) {
	site := api.WatchSite{Name: "App.Acme.com", URL: "https://App.Acme.com/Health?token=ABC", Environment: strp("app.acme.com")}

	for ref, want := range map[string]bool{
		"app.acme.com":                          true,
		"APP.ACME.COM":                          true,
		"https://app.acme.com/Health?token=ABC": true,
		"http://APP.acme.com/Health?token=ABC/": false,
		"app.acme.com/Health?token=ABC":         true,
		"app.acme.com/health?token=abc":         false,
		"https://app.acme.com/Health":           false,
		"other.acme.com":                        false,
		"":                                      false,
	} {
		if got := siteMatches(site, ref); got != want {
			t.Errorf("%q: got %v, want %v", ref, got, want)
		}
	}
}

func TestExplainWatchError(t *testing.T) {
	unavailable := explainWatchError(&api.ErrAPI{Status: 404, Code: "watch_unavailable"})
	if !strings.Contains(unavailable.Error(), "Kool Watch isn't available for this team") {
		t.Errorf("unexpected error %v", unavailable)
	}

	unsupported := explainWatchError(&api.ErrAPI{Status: 404, Message: "The route api/watch/sites could not be found."})
	if !strings.Contains(unsupported.Error(), "doesn't support 'kool cloud watch' yet") {
		t.Errorf("unexpected error %v", unsupported)
	}

	missing := explainWatchError(&api.ErrAPI{Status: 404, Message: "Site not found."})
	if !strings.Contains(missing.Error(), "Site not found.") {
		t.Errorf("a missing site is not a missing route, got %v", missing)
	}
}

// fakeWatchServer is a Kool.dev Cloud with the Kool Watch endpoints
type fakeWatchServer struct {
	mu    sync.Mutex
	calls []string
}

func withFakeWatchServer(t *testing.T) *fakeWatchServer {
	fake := &fakeWatchServer{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fake.mu.Lock()
		defer fake.mu.Unlock()
		body, _ := io.ReadAll(r.Body)
		fake.calls = append(fake.calls, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery+" "+string(body))
		w.Header().Set("Content-Type", "application/json")

		switch {
		case r.Method == "GET" && r.URL.Path == "/api/watch/sites":
			_, _ = io.WriteString(w, `{"plan":{"name":"free","limit":2,"used":1},"sites":[{"id":12,"name":"app.acme.com","url":"https://app.acme.com/","kind":"kool","environment":"app.acme.com","status":"active","last_status":"down","uptime_30d":98.5,"median_ms":340,"cert_days_left":1,"dns_state":"changed","source":"panel","settings":{}}]}`)
		case r.Method == "POST" && r.URL.Path == "/api/watch/sites":
			w.WriteHeader(402)
			_, _ = io.WriteString(w, `{"code":"plan_limit","message":"The free plan covers 2 sites.","plan":{"name":"free","limit":2,"used":2},"next_plan":{"name":"watch.10","sites":10,"price_usd":5},"upgrade_url":"https://kool.dev/watch?upgrade=1"}`)
		default:
			t.Errorf("unexpected call %s %s", r.Method, r.URL.Path)
			w.WriteHeader(404)
		}
	}))

	oldURL := api.BaseURL()
	api.SetBaseURL(server.URL + "/api")
	t.Cleanup(func() {
		server.Close()
		api.SetBaseURL(oldURL)
	})

	return fake
}

// newTestWatchRoot wires kool cloud watch as main does, writing to
// buffers, off a terminal
func newTestWatchRoot(t *testing.T) (root *cobra.Command, stdout *bytes.Buffer) {
	for _, key := range []string{"KOOL_OUTPUT", "KOOL_API_URL", "KOOL_DEPLOY_DOMAIN", "KOOL_CLOUD_TEAM", "KOOL_CLOUD_PROJECT"} {
		t.Setenv(key, "")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KOOL_API_TOKEN", "team-token")

	cloud := NewCloud()
	cloud.Shell().SetErrStream(io.Discard)
	cloudCmd := NewCloudCommand(cloud)
	cloudCmd.AddCommand(NewCloudWatchCommand())

	stdout = new(bytes.Buffer)
	root = &cobra.Command{Use: "kool", PersistentPreRunE: func(*cobra.Command, []string) error { return nil }, SilenceUsage: true, SilenceErrors: true}
	root.AddCommand(cloudCmd)
	root.SetOut(stdout)
	root.SetErr(io.Discard)

	return
}

func TestCloudWatchStatusEndToEndPlain(t *testing.T) {
	fake := withFakeWatchServer(t)
	root, stdout := newTestWatchRoot(t)
	root.SetArgs([]string{"cloud", "watch", "status", "--domain", "app.acme.com"})

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.calls) != 1 || !strings.HasPrefix(fake.calls[0], "GET /api/watch/sites?environment=app.acme.com") {
		t.Errorf("unexpected calls %v", fake.calls)
	}

	out := stdout.String()
	for _, want := range []string{"Kool Watch plan: free, 1 of 2 sites watched\n", "app.acme.com", "down", "98.50%", "340 ms", "changed", "1 day"} {
		if !strings.Contains(out, want) {
			t.Errorf("expected %q in:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b[") {
		t.Errorf("no escape codes off a terminal:\n%q", out)
	}
}

func TestCloudWatchStatusEndToEndJSON(t *testing.T) {
	withFakeWatchServer(t)
	root, stdout := newTestWatchRoot(t)
	root.SetArgs([]string{"cloud", "watch", "status", "--json"})

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var body struct {
		Plan  api.WatchPlan   `json:"plan"`
		Sites []api.WatchSite `json:"sites"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &body); err != nil || body.Plan.Limit != 2 || len(body.Sites) != 1 {
		t.Errorf("expected only the JSON answer on stdout, got %q (%v)", stdout, err)
	}
}

func TestCloudWatchEnableEndToEndPlanLimitJSON(t *testing.T) {
	fake := withFakeWatchServer(t)
	root, stdout := newTestWatchRoot(t)
	root.SetArgs([]string{"cloud", "watch", "enable", "--domain", "app.acme.com", "--json", "--path", "/health"})

	err := root.Execute()
	if err == nil {
		t.Fatal("the plan limit must fail enable")
	}

	if len(fake.calls) != 1 || !strings.Contains(fake.calls[0], `{"environment":"app.acme.com","settings":{"path":"/health"}}`) {
		t.Errorf("unexpected calls %v", fake.calls)
	}
	if stdout.Len() != 0 {
		t.Errorf("nothing on stdout on a failure, got %q", stdout)
	}

	// as main prints it, with --json: one object on stderr
	stderr := new(bytes.Buffer)
	sh := shell.NewShell()
	sh.SetErrStream(stderr)
	sh.Error(err)

	var printed map[string]any
	if jsonErr := json.Unmarshal(stderr.Bytes(), &printed); jsonErr != nil {
		t.Fatalf("expected one JSON error object, got %q", stderr)
	}
	if printed["code"] != "plan_limit" || printed["upgrade_url"] != "https://kool.dev/watch?upgrade=1" || printed["next_plan"] == nil ||
		!strings.Contains(printed["error"].(string), "The free plan covers 2 sites.") || !strings.Contains(printed["hint"].(string), "a person on your team") {
		t.Errorf("unexpected error object %v", printed)
	}
}

func TestCloudWatchNeedsNoDomain(t *testing.T) {
	withFakeWatchServer(t)
	root, _ := newTestWatchRoot(t)
	root.SetArgs([]string{"cloud", "watch", "status"})

	if err := root.Execute(); err != nil {
		t.Errorf("kool cloud watch acts on the team without a domain, got %v", err)
	}
}

// watchedOnHealth is the environment's only site, checking /health
func watchedOnHealth(status string) *api.WatchSites {
	sites := testWatchSites()
	sites.Sites = sites.Sites[:1]
	sites.Sites[0].Status = status
	sites.Sites[0].Settings.Path = "/health"
	return sites
}

func TestCloudWatchEnableResumesTheEnvironmentsSiteWhateverItsPath(t *testing.T) {
	sites := watchedOnHealth("paused")
	fake := &fakeWatchAPI{sites: sites, answer: &api.WatchSiteAnswer{Site: &sites.Sites[0]}}
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "sites,resume 12" {
		t.Errorf("expected the site on /health resumed, not a second one; got %v", fake.calls)
	}
	if !strings.Contains(sh.SuccessLines[0], "again (it was paused)") {
		t.Errorf("expected the resumed line, got %v", sh.SuccessLines)
	}
}

func TestCloudWatchEnableLeavesAnActiveSiteAsItIs(t *testing.T) {
	fake := &fakeWatchAPI{sites: watchedOnHealth("active")}
	cmd, sh, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "sites" || !strings.Contains(sh.SuccessLines[0], "was already watched") {
		t.Errorf("expected nothing changed, got %v %v", fake.calls, sh.SuccessLines)
	}
}

func TestCloudWatchEnableFindsTheSiteOfADomainGivenAsAURL(t *testing.T) {
	sites := watchedOnHealth("paused")
	fake := &fakeWatchAPI{sites: sites, answer: &api.WatchSiteAnswer{Site: &sites.Sites[0]}}
	cmd, _, _ := fakeWatch(fake, "https://app.acme.com", (*KoolCloudWatch).enable)

	if err := cmd.Execute(nil); err != nil {
		t.Fatal(err)
	}
	if strings.Join(fake.calls, ",") != "sites,resume 12" {
		t.Errorf("expected the environment's site resumed, got %v", fake.calls)
	}
}

func TestCloudWatchEnableWithSeveralSitesAsksForThePath(t *testing.T) {
	sites := watchedOnHealth("paused")
	other := sites.Sites[0]
	other.ID, other.Settings.Path = 15, "/up"
	sites.Sites = append(sites.Sites, other)
	fake := &fakeWatchAPI{sites: sites, answer: &api.WatchSiteAnswer{Site: &other}}
	cmd, _, _ := fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)

	err := cmd.Execute(nil)
	if err == nil || !strings.Contains(err.Error(), "--path") || !strings.Contains(err.Error(), "/health, /up") {
		t.Errorf("expected the paths to pick from, got %v", err)
	}
	if strings.Join(fake.calls, ",") != "sites" {
		t.Errorf("expected nothing changed, got %v", fake.calls)
	}

	// with the path, the panel finds it
	fake.calls = nil
	cmd, _, _ = fakeWatch(fake, "app.acme.com", (*KoolCloudWatch).enable)
	cmd.Flags.Path, cmd.Flags.changed = "/up", map[string]bool{"path": true}
	if err := cmd.Execute(nil); err != nil || strings.Join(fake.calls, ",") != "enable" {
		t.Errorf("expected the enable sent, got %v %v", fake.calls, err)
	}
}

func TestWatchResumeCommand(t *testing.T) {
	environment := api.WatchSite{Environment: strp("app.acme.com"), URL: "https://app.acme.com"}
	external := api.WatchSite{URL: "https://www.example.com"}

	for _, test := range []struct {
		site     api.WatchSite
		path     string
		expected string
	}{
		{environment, "/", "kool cloud watch enable --domain app.acme.com --path /"},
		{environment, "", "kool cloud watch enable --domain app.acme.com --path /"},
		{environment, "/health", "kool cloud watch enable --domain app.acme.com --path /health"},
		{external, "", "kool cloud watch enable https://www.example.com"},
		{external, "/up?a=1&b=2", "kool cloud watch enable https://www.example.com --path '/up?a=1&b=2'"},
		{external, "/it's", `kool cloud watch enable https://www.example.com --path '/it'\''s'`},
	} {
		test.site.Settings.Path = test.path
		if got := resumeCommand(&test.site); got != test.expected {
			t.Errorf("expected %q, got %q", test.expected, got)
		}
	}
}

func TestCloudWatchChecksPaused(t *testing.T) {
	const stopped = "Checks are paused because the environment is stopped."

	for name, tc := range map[string]struct {
		field  string
		status string
		reason string
	}{
		"null":                {`"checks_paused":null,`, "unknown", ""},
		"an older Kool Cloud": {``, "unknown", ""},
		"environment stopped": {`"checks_paused":{"code":"environment_stopped","message":"` + stopped + `"},`, "paused", stopped},
		"a code to come":      {`"checks_paused":{"code":"something_new","message":"Not\n checked\u001b now."},`, "paused", "Not checked now."},
		"no message":          {`"checks_paused":{"code":"something_new"},`, "paused", "Checks are paused."},
	} {
		raw := `{"id":12,"name":"app.acme.com","url":"https://app.acme.com/","status":"active",` + tc.field + `"last_status":"unknown"}`
		site := api.WatchSite{}
		if err := json.Unmarshal([]byte(raw), &site); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		fake := &fakeWatchAPI{
			sites:    &api.WatchSites{Sites: []api.WatchSite{site}},
			sitesRaw: json.RawMessage(`{"sites":[` + raw + `]}`),
			answer:   &api.WatchSiteAnswer{Site: &site},
		}

		cmd, sh, table := fakeWatch(fake, "", (*KoolCloudWatch).status)
		if err := cmd.Execute(nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !strings.Contains(table.TableOut, "app.acme.com | "+tc.status+" |") {
			t.Errorf("%s: expected the site %s, got:\n%s", name, tc.status, table.TableOut)
		}
		expected := ""
		if tc.reason != "" {
			expected = "app.acme.com: " + tc.reason
		}
		if out := strings.Join(sh.OutLines, "\n"); out != expected {
			t.Errorf("%s: expected %q below the table, got %q", name, expected, out)
		}

		// --json: the answer as it is
		cmd, sh, _ = fakeWatch(fake, "", (*KoolCloudWatch).status)
		sh.MockIsJSONOutput = true
		if err := cmd.Execute(nil); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		var out struct {
			Sites []map[string]json.RawMessage `json:"sites"`
		}
		assertOneJSONObject(t, sh.OutLines, &out)
		if _, has := out.Sites[0]["checks_paused"]; has != (tc.field != "") || string(out.Sites[0]["last_status"]) != `"unknown"` {
			t.Errorf("%s: expected the raw answer, got %v", name, sh.OutLines)
		}

		// enable and config say it too
		for action, run := range map[string]func(*KoolCloudWatch, []string) error{
			"enable": (*KoolCloudWatch).enable,
			"config": (*KoolCloudWatch).config,
		} {
			cmd, sh, _ = fakeWatch(fake, "", run)
			cmd.Flags.Path, cmd.Flags.changed = "/up", map[string]bool{"path": true}
			if err := cmd.Execute([]string{"https://app.acme.com"}); err != nil {
				t.Fatalf("%s: %s: %v", name, action, err)
			}
			said := ""
			for _, line := range sh.OutLines {
				if !strings.Contains(line, "See how it does:") {
					said += strings.TrimSpace(line)
				}
			}
			if said != tc.reason {
				t.Errorf("%s: %s: expected only %q, got %v", name, action, tc.reason, sh.OutLines)
			}
		}
	}

	// a site paused itself is only that
	if reason := checksPaused(&api.WatchSite{Status: "paused", ChecksPaused: &api.WatchChecksPaused{Message: stopped}}); reason != "" {
		t.Errorf("expected no reason for a paused site, got %q", reason)
	}
}
