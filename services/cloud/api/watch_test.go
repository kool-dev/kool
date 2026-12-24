package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// watchCall is one request the fake Kool Watch got
type watchCall struct {
	method, path, query, contentType, body string
}

// withWatchServer points the API calls at handler, with a fake token
func withWatchServer(t *testing.T, handler func(w http.ResponseWriter, call watchCall)) (*Watch, *[]watchCall) {
	t.Helper()

	calls := &[]watchCall{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		call := watchCall{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, r.Header.Get("Content-type"), string(body)}
		*calls = append(*calls, call)
		handler(w, call)
	}))
	oldBaseURL, oldRequester := apiBaseURL, httpRequester
	apiBaseURL, httpRequester = server.URL, http.DefaultClient
	t.Cleanup(func() {
		server.Close()
		apiBaseURL, httpRequester = oldBaseURL, oldRequester
	})

	return &Watch{newEndpoint: func(method string) Endpoint {
		e := newFakeDefaultEndpoint(method)
		e.env.Set("KOOL_API_TOKEN", "api-token")
		return e
	}}, calls
}

const testWatchSite = `{"id":12,"name":"app.acme.com","url":"https://app.acme.com/","kind":"kool","environment":"app.acme.com","status":"active","last_status":"up","last_checked_at":"2026-12-24T10:00:00Z","uptime_30d":99.95,"median_ms":212,"cert_days_left":52,"dns_state":"ok","source":"kool.cloud.yml","settings":{"path":"/health","method":"GET","expected_codes":[200],"contains":"ok","not_contains":null,"slow_ms":1500,"alert_delay_minutes":2,"dns_record_types":["A","MX"],"maintenance_until":null,"channel_ids":[]}}`

func TestWatchSites(t *testing.T) {
	watch, calls := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		_, _ = io.WriteString(w, `{"plan":{"name":"free","limit":2,"used":1},"sites":[`+testWatchSite+`]}`)
	})

	sites, raw, err := watch.Sites(context.Background(), "app.acme.com")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if call := (*calls)[0]; call.method != "GET" || call.path != "/watch/sites" || call.query != "environment=app.acme.com" || call.body != "" {
		t.Errorf("unexpected request %+v", call)
	}

	site := sites.Sites[0]
	if sites.Plan.Name != "free" || sites.Plan.Limit != 2 || site.ID != 12 || site.EnvironmentDomain() != "app.acme.com" ||
		*site.Uptime30d != 99.95 || *site.MedianMS != 212 || *site.CertDaysLeft != 52 || site.Settings.DNSRecordTypes[1] != "MX" ||
		site.Settings.NotContains != nil || *site.Settings.Contains != "ok" {
		t.Errorf("unexpected answer %+v", sites)
	}

	if !json.Valid(raw) || !strings.Contains(string(raw), `"plan"`) {
		t.Errorf("expected the raw answer, got %s", raw)
	}

	// the team's sites: no filter
	if _, _, err = watch.Sites(context.Background(), ""); err != nil || (*calls)[1].query != "" {
		t.Errorf("expected no query, got %q (%v)", (*calls)[1].query, err)
	}
}

func TestWatchWritesSendJSON(t *testing.T) {
	watch, calls := withWatchServer(t, func(w http.ResponseWriter, call watchCall) {
		if strings.HasPrefix(call.path, "/watch/incidents") {
			_, _ = io.WriteString(w, `{"incident":{"id":481,"site":"app.acme.com","kind":"down","state":"open"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"site":`+testWatchSite+`,"plan":{"name":"free","limit":2,"used":2}}`)
	})
	ctx := context.Background()

	if _, _, err := watch.Enable(ctx, WatchEnableRequest{Environment: "app.acme.com", Settings: map[string]any{"path": "/health"}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watch.Enable(ctx, WatchEnableRequest{URL: "https://example.com"}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watch.Update(ctx, 12, WatchUpdateRequest{Settings: map[string]any{"contains": nil}}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watch.Pause(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if _, _, err := watch.Resume(ctx, 12); err != nil {
		t.Fatal(err)
	}
	if answer, _, err := watch.Ack(ctx, 481); err != nil || answer.Incident.ID != 481 {
		t.Fatalf("unexpected ack: %+v, %v", answer, err)
	}

	expected := []watchCall{
		{"POST", "/watch/sites", "", "application/json", `{"environment":"app.acme.com","settings":{"path":"/health"}}`},
		{"POST", "/watch/sites", "", "application/json", `{"url":"https://example.com"}`},
		{"PATCH", "/watch/sites/12", "", "application/json", `{"settings":{"contains":null}}`},
		{"POST", "/watch/sites/12/pause", "", "application/json", `{}`},
		{"POST", "/watch/sites/12/resume", "", "application/json", `{}`},
		{"POST", "/watch/incidents/481/ack", "", "application/json", `{}`},
	}
	for i, want := range expected {
		if (*calls)[i] != want {
			t.Errorf("call %d:\n got %+v\nwant %+v", i, (*calls)[i], want)
		}
	}
}

func TestWatchIncidents(t *testing.T) {
	watch, calls := withWatchServer(t, func(w http.ResponseWriter, call watchCall) {
		if call.path == "/watch/incidents/481" {
			_, _ = io.WriteString(w, `{"incident":{"id":481,"site_id":12,"site":"app.acme.com","kind":"down","state":"resolved","locations":[{"location":"sa-east-1","error":"connect_refused"}],"url":"https://kool.dev/watch/incidents/481"}}`)
			return
		}
		_, _ = io.WriteString(w, `{"incidents":[{"id":481,"kind":"down","state":"open"}]}`)
	})

	list, _, err := watch.Incidents(context.Background(), WatchIncidentsQuery{SiteID: 12, State: "open", Limit: 5})
	if err != nil || len(list.Incidents) != 1 || list.Incidents[0].ID != 481 {
		t.Fatalf("unexpected incidents: %+v, %v", list, err)
	}
	if call := (*calls)[0]; call.path != "/watch/incidents" || call.query != "limit=5&site=12&state=open" {
		t.Errorf("unexpected request %+v", call)
	}

	one, _, err := watch.Incident(context.Background(), 481)
	if err != nil || one.Incident.Locations[0].Error != "connect_refused" || one.Incident.SiteID != 12 {
		t.Fatalf("unexpected incident: %+v, %v", one, err)
	}
}

func TestWatchSyncEnvironmentConfig(t *testing.T) {
	watch, calls := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		_, _ = io.WriteString(w, `{"site":null,"plan":{"name":"free","limit":2,"used":2},"warning":{"code":"plan_limit","message":"The free plan covers 2 sites.","next_plan":{"name":"watch.10","sites":10,"price_usd":5},"upgrade_url":"https://kool.dev/watch?upgrade=1"}}`)
	})

	answer, err := watch.SyncEnvironmentConfig(context.Background(), "app.acme.com", map[string]any{"path": "/health", "expected": []int{200}})
	if err != nil {
		t.Fatal(err)
	}
	if answer.Site != nil || answer.Warning == nil || answer.Warning.Code != WatchCodePlanLimit || answer.Warning.NextPlan.Sites != 10 || answer.Warning.UpgradeURL == "" {
		t.Errorf("unexpected answer %+v", answer)
	}

	// no block: the file asks for no site, as null
	if _, err = watch.SyncEnvironmentConfig(context.Background(), "app.acme.com", nil); err != nil {
		t.Fatal(err)
	}
	// watch: true, every default
	if _, err = watch.SyncEnvironmentConfig(context.Background(), "app.acme.com", map[string]any{}); err != nil {
		t.Fatal(err)
	}

	for i, body := range []string{`{"watch":{"expected":[200],"path":"/health"}}`, `{"watch":null}`, `{"watch":{}}`} {
		call := (*calls)[i]
		if call.method != "PUT" || call.path != "/watch/environments/app.acme.com/config" || call.contentType != "application/json" || call.body != body {
			t.Errorf("call %d: unexpected request %+v, want body %s", i, call, body)
		}
	}
}

func TestWatchSyncEnvironmentConfigNote(t *testing.T) {
	watch, _ := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		_, _ = io.WriteString(w, `{"site":{"id":12,"status":"paused"},"plan":null,"note":"Paused by a person."}`)
	})

	answer, err := watch.SyncEnvironmentConfig(context.Background(), "app.acme.com", map[string]any{})
	if err != nil || answer.Note != "Paused by a person." || answer.Site.Status != "paused" {
		t.Errorf("expected the note, got %+v, %v", answer, err)
	}
}

func TestWatchPlanLimitError(t *testing.T) {
	watch, _ := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		w.WriteHeader(http.StatusPaymentRequired)
		_, _ = io.WriteString(w, `{"code":"plan_limit","message":"The free plan covers 2 sites.","plan":{"name":"free","limit":2,"used":2},"next_plan":{"name":"watch.10","sites":10,"price_usd":5},"upgrade_url":"https://kool.dev/watch?upgrade=1"}`)
	})

	_, _, err := watch.Enable(context.Background(), WatchEnableRequest{URL: "https://example.com"})

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Status != 402 || apiErr.Code != WatchCodePlanLimit || apiErr.UpgradeURL != "https://kool.dev/watch?upgrade=1" || apiErr.NextPlan.Name != "watch.10" {
		t.Fatalf("unexpected error %#v", err)
	}

	fields := apiErr.ErrorFields()
	if fields["upgrade_url"] != "https://kool.dev/watch?upgrade=1" || fields["plan"] == nil || fields["next_plan"] == nil || fields["code"] != "plan_limit" {
		t.Errorf("expected the plan-limit fields, got %v", fields)
	}
}

func TestWatchAlreadyWatchedErrorCarriesTheSite(t *testing.T) {
	watch, _ := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"code":"already_watched","message":"Already watched.","site":`+testWatchSite+`}`)
	})

	_, _, err := watch.Enable(context.Background(), WatchEnableRequest{Environment: "app.acme.com"})

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Code != WatchCodeAlreadyWatched || apiErr.Site == nil || apiErr.Site.ID != 12 {
		t.Fatalf("unexpected error %#v", err)
	}
}

func TestWatchEscapesTheDomain(t *testing.T) {
	watch, calls := withWatchServer(t, func(w http.ResponseWriter, _ watchCall) {
		_, _ = io.WriteString(w, `{"site":null}`)
	})

	if _, err := watch.SyncEnvironmentConfig(context.Background(), "a/b", nil); err != nil {
		t.Fatal(err)
	}
	if (*calls)[0].path != "/watch/environments/a%2Fb/config" {
		t.Errorf("the domain must be one path segment, got %q", (*calls)[0].path)
	}
}
