package api

import (
	"context"
	"io"
	"net/http"
	"testing"
)

func TestSecretsCalls(t *testing.T) {
	var got string

	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got = r.Method + " " + r.URL.EscapedPath() + " " + r.Header.Get("Content-Type") + " " + string(body)
		switch r.Method {
		case "GET":
			_, _ = io.WriteString(w, `{"secrets":[{"name":"STRIPE_KEY","updated_at":"2026-12-27T10:00:00+00:00"}],"pending":"redeploy"}`)
		case "PUT":
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"name":"STRIPE_KEY","created":true,"pending":"redeploy"}`)
		default:
			_, _ = io.WriteString(w, `{"name":"STRIPE_KEY","pending":"none"}`)
		}
	})
	secrets := &Secrets{newEndpoint: databases.newEndpoint}

	list, _, err := secrets.List(context.Background(), "app.example.com")
	if err != nil || got != "GET /environments/app.example.com/secrets  " || len(list.Secrets) != 1 || list.Secrets[0].Name != "STRIPE_KEY" || list.Pending != SecretsPendingRedeploy {
		t.Errorf("unexpected list: %q %+v %v", got, list, err)
	}

	set, raw, err := secrets.Set(context.Background(), "app.example.com", "STRIPE_KEY", "a \"b\"\nc")
	if err != nil || got != `PUT /environments/app.example.com/secrets/STRIPE_KEY application/json {"value":"a \"b\"\nc"}` || !set.Created || len(raw) == 0 {
		t.Errorf("unexpected set: %q %+v %v", got, set, err)
	}

	removed, _, err := secrets.Remove(context.Background(), "app.example.com", "STRIPE_KEY")
	if err != nil || got != "DELETE /environments/app.example.com/secrets/STRIPE_KEY  " || removed.Pending != SecretsPendingNone {
		t.Errorf("unexpected remove: %q %+v %v", got, removed, err)
	}
}
