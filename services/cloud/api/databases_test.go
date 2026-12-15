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

const testDatabasePassword = "db-Pa55word-xyz"

// withDatabasesServer points the API calls at handler, with a fake token
func withDatabasesServer(t *testing.T, handler http.HandlerFunc) *Databases {
	t.Helper()

	server := httptest.NewServer(handler)
	oldBaseURL, oldRequester := apiBaseURL, httpRequester
	apiBaseURL, httpRequester = server.URL, http.DefaultClient
	t.Cleanup(func() {
		server.Close()
		apiBaseURL, httpRequester = oldBaseURL, oldRequester
	})

	return &Databases{newEndpoint: func(method string) Endpoint {
		e := newFakeDefaultEndpoint(method)
		e.env.Set("KOOL_API_TOKEN", "api-token")
		return e
	}}
}

func TestDatabasesList(t *testing.T) {
	var gotMethod, gotPath, gotAuth string

	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath, gotAuth = r.Method, r.URL.Path, r.Header.Get("Authorization")
		_, _ = io.WriteString(w, `[
			{"id":7,"kind":"managed","name":"db-orders","engine":"postgresql","version":"16","status":"running","cluster_id":3,"cluster":"main","environment":null,"service":null,"tunnel_command":"kool cloud tunnel --database db-orders","extra":"kept"},
			{"id":9,"kind":"shared","name":"e12_mysql","engine":"mysql","version":null,"status":"active","cluster_id":3,"cluster":"main","environment":"app.example.com","service":"mysql"}
		]`)
	})

	rows, raw, err := databases.List(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotMethod != "GET" || gotPath != "/db/list" || gotAuth != "Bearer api-token" {
		t.Errorf("unexpected request: %s %s (%s)", gotMethod, gotPath, gotAuth)
	}

	if len(rows) != 2 || rows[0].Name != "db-orders" || rows[0].Kind != DatabaseKindManaged || rows[0].ClusterID != 3 ||
		rows[1].Kind != DatabaseKindShared || rows[1].Environment != "app.example.com" || rows[1].Service != "mysql" {
		t.Errorf("unexpected rows: %+v", rows)
	}

	if len(raw) != 2 || !strings.Contains(string(raw[0]), `"extra":"kept"`) {
		t.Errorf("raw rows must be kept as the API sent them: %s", raw)
	}
}

func TestDatabasesListEmpty(t *testing.T) {
	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `[]`)
	})

	rows, raw, err := databases.List(context.Background())
	if err != nil || len(rows) != 0 || raw == nil {
		t.Errorf("expected no rows and an empty raw list, got %+v, %v, %v", rows, raw, err)
	}
}

func TestDatabasesSecret(t *testing.T) {
	var gotPath string

	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{"id":7,"kind":"managed","name":"db-orders","engine":"mysql","host":"db.ns.svc","port":3306,"database":"orders","username":"app","password":"`+testDatabasePassword+`","url":"mysql://app:`+testDatabasePassword+`@db.ns.svc:3306/orders","note":null}`)
	})

	secret, raw, err := databases.Secret(context.Background(), "db-orders")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotPath != "/db/db-orders/secret" {
		t.Errorf("unexpected path %q", gotPath)
	}

	if secret.Password != testDatabasePassword || secret.Port != 3306 || secret.Host != "db.ns.svc" || secret.Username != "app" {
		t.Errorf("unexpected secret: name %q, port %d, host %q", secret.Name, secret.Port, secret.Host)
	}

	if !json.Valid(raw) {
		t.Errorf("expected the raw answer")
	}
}

func TestDatabasesSecretEscapesTheRef(t *testing.T) {
	var gotPath string

	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.EscapedPath()
		_, _ = io.WriteString(w, `{}`)
	})

	if _, _, err := databases.Secret(context.Background(), "a/b"); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if gotPath != "/db/a%2Fb/secret" {
		t.Errorf("the ref must be one path segment, got %q", gotPath)
	}
}

func TestDatabasesSecretErrorCode(t *testing.T) {
	databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusConflict)
		_, _ = io.WriteString(w, `{"message":"The name \"orders\" matches 2 databases.","code":"database_name_ambiguous","ids":[7,9]}`)
	})

	_, _, err := databases.Secret(context.Background(), "orders")

	var apiErr *ErrAPI
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusConflict || apiErr.Code != "database_name_ambiguous" {
		t.Fatalf("expected a 409 API error with its code, got %#v", err)
	}
}

func TestDatabaseErrorHint(t *testing.T) {
	for code, expected := range map[string]string{
		"database_not_found":          "kool cloud db list",
		"database_name_ambiguous":     "Pass the id instead",
		"database_not_in_token_scope": "",
		"":                            "",
	} {
		if hint := DatabaseErrorHint(code); (expected == "" && hint != "") || !strings.Contains(hint, expected) {
			t.Errorf("unexpected hint for %q: %q", code, hint)
		}
	}
}

func TestDatabasesSecretVerboseRedactsCredentials(t *testing.T) {
	for engine, url := range map[string]string{
		"mysql":      "mysql://app:" + testDatabasePassword + "@db.ns.svc:3306/orders",
		"postgresql": "postgresql://app:" + testDatabasePassword + "@db.ns.svc:5432/orders",
		"redis":      "redis://:" + testDatabasePassword + "@db.ns.svc:6379",
		"mongodb":    "mongodb://app:" + testDatabasePassword + "@db.ns.svc:27017/orders",
	} {
		t.Run(engine, func(t *testing.T) {
			verbose := new(bytes.Buffer)
			oldVerboseOutput := verboseOutput
			verboseOutput = verbose
			t.Cleanup(func() { verboseOutput = oldVerboseOutput })

			body, _ := json.Marshal(map[string]any{
				"id": 7, "kind": "managed", "name": "db-orders", "engine": engine, "host": "db.ns.svc", "port": 3306,
				"database": "orders", "username": "app", "password": testDatabasePassword, "url": url,
			})
			databases := withDatabasesServer(t, func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write(body)
			})
			newEndpoint := databases.newEndpoint
			databases.newEndpoint = func(method string) Endpoint {
				e := newEndpoint(method)
				e.(*DefaultEndpoint).env.Set("KOOL_VERBOSE", "1")
				return e
			}

			secret, _, err := databases.Secret(context.Background(), "db-orders")
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if secret.Password != testDatabasePassword || secret.URL != url {
				t.Error("the answer itself must keep its credentials, only --verbose redacts them")
			}

			output := verbose.String()
			if output == "" {
				t.Fatal("expected verbose output")
			}

			if strings.Contains(output, testDatabasePassword) {
				t.Errorf("--verbose printed the password: %s", output)
			}

			if !strings.Contains(output, `"host":"db.ns.svc"`) {
				t.Errorf("expected the rest of the answer in the verbose output: %s", output)
			}
		})
	}
}
