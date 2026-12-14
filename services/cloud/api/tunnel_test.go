package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const (
	testTunnelToken    = "eyJhbGciOiJSUzI1NiJ9.kubeTokenAbc123XyZ.signatureQwErTy789"
	testTunnelPassword = "db-Pa55word-xyz"
	testTunnelCA       = "-----BEGIN CERTIFICATE-----\nMIIBdzCCAR2gAwIBAgIBADAKBggqhkjOPQQDAjAjMSEwHwYDVQQDDBhrM3Mtc2Vy\n-----END CERTIFICATE-----\n"
)

func testTunnelSessionJSON() string {
	raw, _ := json.Marshal(map[string]any{
		"id":            "sess-1",
		"status":        "ready",
		"expires_at":    "2030-01-01T08:00:00Z",
		"ping_interval": 30,
		"target":        map[string]any{"kind": "database", "name": "database", "engine": "mysql", "remote_port": 3306},
		"connection":    map[string]any{"scheme": "mysql", "username": "app", "password": testTunnelPassword, "database": "app"},
		"kube": map[string]any{
			"server": "https://cluster.example.com:6443", "ca": testTunnelCA, "token": testTunnelToken,
			"token_expires_at": "2030-01-01T01:00:00Z", "namespace": "ns", "pod": "tunnel-pod", "port": 3306,
		},
	})

	return string(raw)
}

// withTunnelServer points the API calls at handler, with a fake token
func withTunnelServer(t *testing.T, handler http.HandlerFunc) *Tunnels {
	t.Helper()

	server := httptest.NewServer(handler)
	oldBaseURL, oldRequester := apiBaseURL, httpRequester
	apiBaseURL, httpRequester = server.URL, http.DefaultClient
	t.Cleanup(func() {
		server.Close()
		apiBaseURL, httpRequester = oldBaseURL, oldRequester
	})

	return &Tunnels{newEndpoint: func(method string) Endpoint {
		e := newFakeDefaultEndpoint(method)
		e.env.Set("KOOL_API_TOKEN", "api-token")
		return e
	}}
}

func TestTunnelsOpen(t *testing.T) {
	var (
		gotMethod, gotPath, gotContentType, gotAuth string
		gotBody                                     map[string]any
	)

	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.Path
		gotContentType, gotAuth = r.Header.Get("Content-Type"), r.Header.Get("Authorization")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, testTunnelSessionJSON())
	})

	session, err := tunnels.Open(context.Background(), TunnelOpenRequest{Domain: "app.example.com", Service: "database", Port: 3306})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotMethod != "POST" || gotPath != "/tunnel" || gotContentType != "application/json" || gotAuth != "Bearer api-token" {
		t.Errorf("unexpected request: %s %s (%s, %s)", gotMethod, gotPath, gotContentType, gotAuth)
	}

	if gotBody["domain"] != "app.example.com" || gotBody["service"] != "database" || gotBody["port"] != float64(3306) {
		t.Errorf("unexpected body: %v", gotBody)
	}
	if _, sent := gotBody["database_id"]; sent {
		t.Errorf("database_id must be left out of a service tunnel: %v", gotBody)
	}

	if session.ID != "sess-1" || session.Kube == nil || session.Kube.Token != testTunnelToken || session.Kube.Port != 3306 ||
		session.Connection == nil || session.Connection.Password != testTunnelPassword || session.Target.Engine != "mysql" {
		t.Errorf("unexpected session: %+v", session)
	}
}

func TestTunnelsOpenDatabase(t *testing.T) {
	var gotBody map[string]any

	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"sess-2","status":"starting","target":{"kind":"database"},"connection":null,"kube":null}`)
	})

	session, err := tunnels.Open(context.Background(), TunnelOpenRequest{DatabaseID: 123})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(gotBody) != 1 || gotBody["database_id"] != float64(123) {
		t.Errorf("expected only database_id in the body, got %v", gotBody)
	}

	if session.Status != TunnelStatusStarting || session.Kube != nil || session.Connection != nil {
		t.Errorf("unexpected session: %+v", session)
	}
}

func TestTunnelsOpenPortsError(t *testing.T) {
	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnprocessableEntity)
		_, _ = io.WriteString(w, `{"message":"Pick a port.","ports":[80,9000]}`)
	})

	_, err := tunnels.Open(context.Background(), TunnelOpenRequest{Domain: "d", Service: "app"})

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Status != 422 || len(apiErr.Ports) != 2 || apiErr.Message != "Pick a port." {
		t.Fatalf("expected a 422 API error with the ports, got %#v", err)
	}
}

func TestTunnelsRefreshAndClose(t *testing.T) {
	var calls []string

	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls = append(calls, r.Method+" "+r.URL.Path)
		switch r.Method {
		case "DELETE":
			w.WriteHeader(http.StatusNoContent)
		default:
			_, _ = io.WriteString(w, testTunnelSessionJSON())
		}
	})

	if session, err := tunnels.Refresh(context.Background(), "sess-1"); err != nil || session.Kube.Pod != "tunnel-pod" {
		t.Errorf("unexpected refresh result: %+v, %v", session, err)
	}

	if err := tunnels.Close(context.Background(), "sess-1"); err != nil {
		t.Errorf("a 204 must close without error, got %v", err)
	}

	if strings.Join(calls, ",") != "POST /tunnel/sess-1/refresh,DELETE /tunnel/sess-1" {
		t.Errorf("unexpected calls: %v", calls)
	}
}

func TestTunnelsRefreshGone(t *testing.T) {
	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusGone)
		_, _ = io.WriteString(w, `{"message":"The tunnel session expired."}`)
	})

	_, err := tunnels.Refresh(context.Background(), "sess-1")

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusGone {
		t.Errorf("expected a 410 API error, got %v", err)
	}
}

func TestTunnelsVerboseRedactsCredentials(t *testing.T) {
	verbose := new(bytes.Buffer)
	oldVerboseOutput := verboseOutput
	verboseOutput = verbose
	t.Cleanup(func() { verboseOutput = oldVerboseOutput })

	tunnels := withTunnelServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, testTunnelSessionJSON())
	})
	newEndpoint := tunnels.newEndpoint
	tunnels.newEndpoint = func(method string) Endpoint {
		e := newEndpoint(method)
		e.(*DefaultEndpoint).env.Set("KOOL_VERBOSE", "1")
		return e
	}

	session, err := tunnels.Refresh(context.Background(), "sess-1")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if session.Kube.Token != testTunnelToken || session.Connection.Password != testTunnelPassword || session.Kube.CA != testTunnelCA {
		t.Error("the session itself must keep its credentials, only --verbose redacts them")
	}

	output := verbose.String()
	if output == "" {
		t.Fatal("expected verbose output")
	}

	for _, secret := range []string{testTunnelToken, "kubeTokenAbc123XyZ", testTunnelPassword, "MIIBdzCCAR2gAwIBAgIBADAKBggqhkjOPQQDAjAjMSEwHwYDVQQDDBhrM3Mtc2Vy"} {
		if strings.Contains(output, secret) {
			t.Errorf("--verbose printed a credential (%q): %s", secret, output)
		}
	}

	if !strings.Contains(output, `"pod":"tunnel-pod"`) {
		t.Errorf("expected the rest of the session in the verbose output: %s", output)
	}
}
