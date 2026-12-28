package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
)

// Kool Watch error codes
const (
	// WatchCodePlanLimit is a site the team's Watch plan has no room for
	// (HTTP 402)
	WatchCodePlanLimit = "plan_limit"
	// WatchCodeUnavailable is Kool Watch being off for the team (HTTP 404)
	WatchCodeUnavailable = "watch_unavailable"
	// WatchCodeAlreadyWatched is a URL or environment already watched
	// (HTTP 409), whose site comes with the answer
	WatchCodeAlreadyWatched = "already_watched"
)

// WatchPlan is the team's Kool Watch plan: how many sites it covers, and
// how many are watched
type WatchPlan struct {
	Name  string `json:"name"`
	Limit int    `json:"limit"`
	Used  int    `json:"used"`
}

// WatchNextPlan is the plan that would make room for one more site
type WatchNextPlan struct {
	Name     string  `json:"name"`
	Sites    int     `json:"sites"`
	PriceUSD float64 `json:"price_usd"`
}

// WatchPlanLimit is the plan-limit answer: HTTP 402 when enabling or
// resuming, or the warning of an environment's config sync
type WatchPlanLimit struct {
	Code       string         `json:"code"`
	Message    string         `json:"message"`
	Plan       *WatchPlan     `json:"plan"`
	NextPlan   *WatchNextPlan `json:"next_plan"`
	UpgradeURL string         `json:"upgrade_url"`
}

// WatchSiteSettings are the checks of a watched site
type WatchSiteSettings struct {
	Path              string   `json:"path"`
	Method            string   `json:"method"`
	ExpectedCodes     []int    `json:"expected_codes"`
	Contains          *string  `json:"contains"`
	NotContains       *string  `json:"not_contains"`
	SlowMS            *int     `json:"slow_ms"`
	AlertDelayMinutes *int     `json:"alert_delay_minutes"`
	DNSRecordTypes    []string `json:"dns_record_types"`
	MaintenanceUntil  *string  `json:"maintenance_until"`
	ChannelIDs        []int64  `json:"channel_ids"`
}

// WatchChecksPaused is why an active site is not checked now, such as its
// environment being stopped; Message is a sentence to show, whatever the code
type WatchChecksPaused struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// WatchSite is a site Kool Watch checks: an environment of the team
// (kind kool) or any URL (kind external)
type WatchSite struct {
	ID            int64             `json:"id"`
	Name          string            `json:"name"`
	URL           string            `json:"url"`
	Kind          string            `json:"kind"`
	Environment   *string           `json:"environment"`
	Status        string            `json:"status"`
	LastStatus    string            `json:"last_status"`
	LastCheckedAt *string           `json:"last_checked_at"`
	Uptime30d     *float64          `json:"uptime_30d"`
	MedianMS      *int              `json:"median_ms"`
	CertDaysLeft  *int              `json:"cert_days_left"`
	DNSState      string            `json:"dns_state"`
	Source        string            `json:"source"`
	Settings      WatchSiteSettings `json:"settings"`

	// ChecksPaused is nil for a site being checked, or paused itself, and
	// with a Kool.dev Cloud that does not tell
	ChecksPaused *WatchChecksPaused `json:"checks_paused"`
}

// EnvironmentDomain is the domain of the environment the site watches, or
// empty for an external URL
func (s WatchSite) EnvironmentDomain() string {
	if s.Environment == nil {
		return ""
	}
	return *s.Environment
}

// WatchIncidentLocation is what one probe location saw
type WatchIncidentLocation struct {
	Location string `json:"location"`
	Error    string `json:"error"`
}

// WatchIncident is a site being down, slow, its DNS changing or its
// certificate expiring
type WatchIncident struct {
	ID             int64                   `json:"id"`
	SiteID         int64                   `json:"site_id"`
	Site           string                  `json:"site"`
	Kind           string                  `json:"kind"`
	State          string                  `json:"state"`
	StartedAt      *string                 `json:"started_at"`
	ConfirmedAt    *string                 `json:"confirmed_at"`
	ResolvedAt     *string                 `json:"resolved_at"`
	AcknowledgedAt *string                 `json:"acknowledged_at"`
	AlertedAt      *string                 `json:"alerted_at"`
	DuringDeploy   bool                    `json:"during_deploy"`
	Locations      []WatchIncidentLocation `json:"locations"`
	Cause          *string                 `json:"cause"`
	URL            string                  `json:"url"`
}

// WatchSites is the answer of GET watch/sites
type WatchSites struct {
	Plan  *WatchPlan  `json:"plan"`
	Sites []WatchSite `json:"sites"`
}

// WatchSiteAnswer is the answer of the calls on one site
type WatchSiteAnswer struct {
	Site *WatchSite `json:"site"`
	Plan *WatchPlan `json:"plan"`
}

// WatchIncidents is the answer of GET watch/incidents
type WatchIncidents struct {
	Incidents []WatchIncident `json:"incidents"`
}

// WatchIncidentAnswer is the answer of the calls on one incident
type WatchIncidentAnswer struct {
	Incident *WatchIncident `json:"incident"`
}

// WatchConfigSync is the answer of PUT watch/environments/{domain}/config:
// the environment's site (nil when the plan had no room, or there is none),
// the plan-limit warning when it had no room, and a note for people (a
// site a person paused, which the file does not resume)
type WatchConfigSync struct {
	Site    *WatchSite      `json:"site"`
	Plan    *WatchPlan      `json:"plan"`
	Warning *WatchPlanLimit `json:"warning"`
	Note    string          `json:"note"`
}

// WatchEnableRequest is the body of POST watch/sites: exactly one of
// Environment and URL
type WatchEnableRequest struct {
	Environment string         `json:"environment,omitempty"`
	URL         string         `json:"url,omitempty"`
	Name        string         `json:"name,omitempty"`
	Settings    map[string]any `json:"settings,omitempty"`
}

// WatchUpdateRequest is the body of PATCH watch/sites/{id}
type WatchUpdateRequest struct {
	Name     string         `json:"name,omitempty"`
	Settings map[string]any `json:"settings,omitempty"`
}

// WatchIncidentsQuery filters GET watch/incidents
type WatchIncidentsQuery struct {
	SiteID int64
	// State is open or all
	State string
	Limit int
}

// Watch calls the Kool Watch endpoints
type Watch struct {
	// newEndpoint builds the endpoint for each call; tests swap it
	newEndpoint func(method string) Endpoint
}

// NewWatch creates a caller for the Kool Watch endpoints
func NewWatch() *Watch {
	return &Watch{newEndpoint: func(method string) Endpoint {
		return NewDefaultEndpoint(method)
	}}
}

// call makes one call, decoding the answer into out; raw is the answer as
// the API sent it, for --json
func (w *Watch) call(ctx context.Context, method, path string, query url.Values, body any, out any) (raw json.RawMessage, err error) {
	e := w.newEndpoint(method)
	e.SetPath(path)
	e.SetContext(ctx)

	for key, values := range query {
		for _, value := range values {
			e.Query().Add(key, value)
		}
	}

	if body != nil {
		var encoded []byte
		if encoded, err = json.Marshal(body); err != nil {
			return
		}
		e.SetRawBody(bytes.NewReader(encoded))
		e.SetContentType("application/json")
	} else if method != "GET" {
		// an empty JSON body, so the panel parses no form
		e.SetRawBody(bytes.NewReader([]byte("{}")))
		e.SetContentType("application/json")
	}

	raw = json.RawMessage{}
	e.SetResponseReceiver(&raw)
	if err = e.DoCall(); err != nil {
		return nil, err
	}

	if len(raw) == 0 {
		raw = json.RawMessage("{}")
	}

	if out != nil {
		if err = json.Unmarshal(raw, out); err != nil {
			return nil, fmt.Errorf("unexpected Kool Watch answer from Kool.dev Cloud: %v", err)
		}
	}

	return
}

// Sites lists the team's watched sites and its plan (GET watch/sites),
// only the environment's when environment is set
func (w *Watch) Sites(ctx context.Context, environment string) (sites *WatchSites, raw json.RawMessage, err error) {
	query := url.Values{}
	if environment != "" {
		query.Set("environment", environment)
	}

	sites = &WatchSites{}
	if raw, err = w.call(ctx, "GET", "watch/sites", query, nil, sites); err != nil {
		return nil, nil, err
	}
	return
}

// Enable starts watching an environment or a URL (POST watch/sites)
func (w *Watch) Enable(ctx context.Context, request WatchEnableRequest) (answer *WatchSiteAnswer, raw json.RawMessage, err error) {
	answer = &WatchSiteAnswer{}
	if raw, err = w.call(ctx, "POST", "watch/sites", nil, request, answer); err != nil {
		return nil, nil, err
	}
	return
}

// Update changes the name or the checks of a site (PATCH watch/sites/{id})
func (w *Watch) Update(ctx context.Context, id int64, request WatchUpdateRequest) (answer *WatchSiteAnswer, raw json.RawMessage, err error) {
	answer = &WatchSiteAnswer{}
	if raw, err = w.call(ctx, "PATCH", sitePath(id, ""), nil, request, answer); err != nil {
		return nil, nil, err
	}
	return
}

// Pause stops checking a site (POST watch/sites/{id}/pause)
func (w *Watch) Pause(ctx context.Context, id int64) (answer *WatchSiteAnswer, raw json.RawMessage, err error) {
	answer = &WatchSiteAnswer{}
	if raw, err = w.call(ctx, "POST", sitePath(id, "pause"), nil, nil, answer); err != nil {
		return nil, nil, err
	}
	return
}

// Resume checks a paused site again (POST watch/sites/{id}/resume)
func (w *Watch) Resume(ctx context.Context, id int64) (answer *WatchSiteAnswer, raw json.RawMessage, err error) {
	answer = &WatchSiteAnswer{}
	if raw, err = w.call(ctx, "POST", sitePath(id, "resume"), nil, nil, answer); err != nil {
		return nil, nil, err
	}
	return
}

// Incidents lists incidents (GET watch/incidents)
func (w *Watch) Incidents(ctx context.Context, filter WatchIncidentsQuery) (incidents *WatchIncidents, raw json.RawMessage, err error) {
	query := url.Values{}
	if filter.SiteID > 0 {
		query.Set("site", strconv.FormatInt(filter.SiteID, 10))
	}
	if filter.State != "" {
		query.Set("state", filter.State)
	}
	if filter.Limit > 0 {
		query.Set("limit", strconv.Itoa(filter.Limit))
	}

	incidents = &WatchIncidents{}
	if raw, err = w.call(ctx, "GET", "watch/incidents", query, nil, incidents); err != nil {
		return nil, nil, err
	}
	return
}

// Incident reads one incident (GET watch/incidents/{id})
func (w *Watch) Incident(ctx context.Context, id int64) (answer *WatchIncidentAnswer, raw json.RawMessage, err error) {
	answer = &WatchIncidentAnswer{}
	if raw, err = w.call(ctx, "GET", fmt.Sprintf("watch/incidents/%d", id), nil, nil, answer); err != nil {
		return nil, nil, err
	}
	return
}

// Ack acknowledges an incident (POST watch/incidents/{id}/ack)
func (w *Watch) Ack(ctx context.Context, id int64) (answer *WatchIncidentAnswer, raw json.RawMessage, err error) {
	answer = &WatchIncidentAnswer{}
	if raw, err = w.call(ctx, "POST", fmt.Sprintf("watch/incidents/%d/ack", id), nil, nil, answer); err != nil {
		return nil, nil, err
	}
	return
}

// SyncEnvironmentConfig sends the watch block of an environment's
// kool.cloud.yml (PUT watch/environments/{domain}/config); a nil config is
// a file with no block, which pauses a site the file enabled
func (w *Watch) SyncEnvironmentConfig(ctx context.Context, domain string, config map[string]any) (answer *WatchConfigSync, err error) {
	answer = &WatchConfigSync{}
	body := map[string]any{"watch": nil}
	if config != nil {
		body["watch"] = config
	}

	if _, err = w.call(ctx, "PUT", fmt.Sprintf("watch/environments/%s/config", url.PathEscape(domain)), nil, body, answer); err != nil {
		return nil, err
	}
	return
}

func sitePath(id int64, action string) string {
	if action == "" {
		return fmt.Sprintf("watch/sites/%d", id)
	}
	return fmt.Sprintf("watch/sites/%d/%s", id, action)
}
