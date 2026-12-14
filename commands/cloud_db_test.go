package commands

import (
	"context"
	"encoding/json"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/core/shell"
	"kool-dev/kool/services/cloud/api"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

const testDBPassword = "db-Pa55word-xyz"

type fakeDatabasesAPI struct {
	rows      []api.Database
	raw       []json.RawMessage
	secret    *api.DatabaseSecret
	secretRaw json.RawMessage
	err       error
	refs      []string
	listed    int
}

func (f *fakeDatabasesAPI) List(context.Context) ([]api.Database, []json.RawMessage, error) {
	f.listed++
	return f.rows, f.raw, f.err
}

func (f *fakeDatabasesAPI) Secret(_ context.Context, ref string) (*api.DatabaseSecret, json.RawMessage, error) {
	f.refs = append(f.refs, ref)
	return f.secret, f.secretRaw, f.err
}

func fakeDBList(fake *fakeDatabasesAPI) (*KoolCloudDBList, *shell.FakeShell, *shell.FakeTableWriter) {
	sh, table := &shell.FakeShell{}, &shell.FakeTableWriter{}
	return &KoolCloudDBList{DefaultKoolService{sh}, environment.NewFakeEnvStorage(), fake, table}, sh, table
}

func fakeDBSecret(fake *fakeDatabasesAPI, field string) (*KoolCloudDBSecret, *shell.FakeShell) {
	sh := &shell.FakeShell{}
	return &KoolCloudDBSecret{DefaultKoolService{sh}, &KoolCloudDBSecretFlags{Field: field}, environment.NewFakeEnvStorage(), fake}, sh
}

func testDBSecret() (*api.DatabaseSecret, json.RawMessage) {
	secret := &api.DatabaseSecret{
		ID: 7, Kind: api.DatabaseKindManaged, Name: "db-orders", Engine: "mysql", Host: "db.ns.svc", Port: 3306,
		Database: "orders", Username: "app", Password: testDBPassword, URL: "mysql://app:" + testDBPassword + "@db.ns.svc:3306/orders",
	}
	raw, _ := json.Marshal(secret)
	return secret, raw
}

func TestCloudDBListTable(t *testing.T) {
	fake := &fakeDatabasesAPI{rows: []api.Database{
		{ID: 9, Kind: api.DatabaseKindShared, Name: "e12_mysql", Engine: "mysql", Status: "active", Environment: "app.example.com", Service: "mysql"},
		{ID: 8, Kind: api.DatabaseKindManaged, Name: "db-users", Engine: "postgresql", Version: "16", Status: "running", ClusterID: 3},
		{ID: 7, Kind: api.DatabaseKindManaged, Name: "db-orders", Engine: "mysql", Version: "8.4", Status: "running", Cluster: "main"},
	}}
	list, sh, table := fakeDBList(fake)

	if err := list.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	expected := "Name | Kind | Engine | Version | Status | Where | ID\n" +
		"db-orders | managed | mysql | 8.4 | running | cluster main | 7\n" +
		"db-users | managed | postgresql | 16 | running | cluster 3 | 8\n" +
		"e12_mysql | shared | mysql | - | active | app.example.com (service mysql) | 9\n"
	if table.TableOut != expected {
		t.Errorf("unexpected table:\n%s", table.TableOut)
	}

	if len(sh.OutLines) != 0 {
		t.Errorf("only the table is expected on stdout, got %v", sh.OutLines)
	}
}

func TestCloudDBListEmpty(t *testing.T) {
	list, sh, table := fakeDBList(&fakeDatabasesAPI{})

	if err := list.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if table.CalledRender || len(sh.OutLines) != 1 || !strings.Contains(sh.OutLines[0], "No databases") {
		t.Errorf("expected the no-databases line, got %v", sh.OutLines)
	}
}

func TestCloudDBListJSON(t *testing.T) {
	fake := &fakeDatabasesAPI{
		rows: []api.Database{{ID: 7, Name: "db-orders"}},
		raw:  []json.RawMessage{json.RawMessage(`{"id":7,"name":"db-orders","extra":"kept"}`)},
	}
	list, sh, table := fakeDBList(fake)
	sh.MockIsJSONOutput = true

	if err := list.Execute(nil); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if table.CalledRender || len(sh.OutLines) != 1 || sh.OutLines[0] != `[{"id":7,"name":"db-orders","extra":"kept"}]` {
		t.Errorf("expected the raw rows as one JSON array, got %v", sh.OutLines)
	}
}

func TestCloudDBListErrorHint(t *testing.T) {
	list, _, _ := fakeDBList(&fakeDatabasesAPI{err: &api.ErrAPI{Status: 404, Message: "Database \"x\" not found.", Code: "database_not_found"}})

	err := list.Execute(nil)

	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) || !strings.Contains(apiErr.Hint, "kool cloud db list") {
		t.Errorf("expected the database_not_found hint, got %v", err)
	}
}

func TestCloudDBSecretHuman(t *testing.T) {
	secret, raw := testDBSecret()
	fake := &fakeDatabasesAPI{secret: secret, secretRaw: raw}
	cmd, sh := fakeDBSecret(fake, "")

	if err := cmd.Execute([]string{" db-orders "}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fake.refs) != 1 || fake.refs[0] != "db-orders" {
		t.Errorf("unexpected refs: %v", fake.refs)
	}

	out := strings.Join(sh.OutLines, "\n")
	for _, expected := range []string{"Database db-orders (mysql, managed)", "Host:", "db.ns.svc", "Port:", "3306", "Username:", "app", "Password:", "URL:"} {
		if !strings.Contains(out, expected) {
			t.Errorf("expected %q in the output", expected)
		}
	}

	if !strings.Contains(strings.Join(sh.InfoLines, "\n"), "kool cloud tunnel --database db-orders") {
		t.Errorf("expected the tunnel hint, got %v", sh.InfoLines)
	}

	if strings.Contains(strings.Join(sh.InfoLines, "\n"), testDBPassword) {
		t.Error("the password must be on stdout only")
	}
}

func TestCloudDBSecretField(t *testing.T) {
	secret, raw := testDBSecret()

	for field, expected := range map[string]string{
		"password": testDBPassword,
		"PASSWORD": testDBPassword,
		"port":     "3306",
		"host":     "db.ns.svc",
		"username": "app",
		"database": "orders",
		"url":      secret.URL,
	} {
		t.Run(field, func(t *testing.T) {
			cmd, sh := fakeDBSecret(&fakeDatabasesAPI{secret: secret, secretRaw: raw}, field)

			if err := cmd.Execute([]string{"7"}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(sh.OutLines) != 1 || sh.OutLines[0] != expected || len(sh.InfoLines) != 0 {
				t.Errorf("expected only the %s on stdout, got %d lines", field, len(sh.OutLines))
			}
		})
	}
}

func TestCloudDBSecretMissingField(t *testing.T) {
	secret := &api.DatabaseSecret{ID: 5, Name: "db-search", Engine: "elasticsearch", Host: "es.ns.svc", Port: 9200, Note: "This engine has no application user."}
	cmd, sh := fakeDBSecret(&fakeDatabasesAPI{secret: secret, secretRaw: json.RawMessage(`{}`)}, "password")

	err := cmd.Execute([]string{"db-search"})
	if err == nil || !strings.Contains(err.Error(), "database db-search has no password: This engine has no application user.") {
		t.Errorf("expected a no-password error with the note, got %v", err)
	}

	if len(sh.OutLines) != 0 {
		t.Errorf("nothing is expected on stdout, got %v", sh.OutLines)
	}
}

func TestCloudDBSecretJSON(t *testing.T) {
	secret, raw := testDBSecret()
	cmd, sh := fakeDBSecret(&fakeDatabasesAPI{secret: secret, secretRaw: raw}, "")
	sh.MockIsJSONOutput = true

	if err := cmd.Execute([]string{"db-orders"}); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var got map[string]any
	if len(sh.OutLines) != 1 || json.Unmarshal([]byte(sh.OutLines[0]), &got) != nil || got["password"] != testDBPassword {
		t.Errorf("expected the answer as one JSON object on stdout")
	}

	if len(sh.InfoLines) != 0 {
		t.Errorf("no hint is expected in JSON mode, got %v", sh.InfoLines)
	}
}

func TestCloudDBSecretBadInput(t *testing.T) {
	for name, tc := range map[string]struct {
		ref, field, expected string
	}{
		"bad ref":   {"a/b", "", "pass the id or the name"},
		"empty":     {"  ", "", "pass the id or the name"},
		"zero":      {"0", "", "pass the id or the name"},
		"bad field": {"db-orders", "root_password", "--field takes one of"},
	} {
		t.Run(name, func(t *testing.T) {
			fake := &fakeDatabasesAPI{}
			cmd, _ := fakeDBSecret(fake, tc.field)

			err := cmd.Execute([]string{tc.ref})
			if err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Errorf("expected an error with %q, got %v", tc.expected, err)
			}

			if len(fake.refs) != 0 {
				t.Error("the API must not be called on bad input")
			}
		})
	}
}

func TestCloudDBSecretErrorKeepsAPIHint(t *testing.T) {
	cmd, _ := fakeDBSecret(&fakeDatabasesAPI{err: &api.ErrAPI{Status: 404, Message: "m", Code: "database_not_found", Hint: "from the API"}}, "")

	var apiErr *api.ErrAPI
	if err := cmd.Execute([]string{"x"}); !errors.As(err, &apiErr) || apiErr.Hint != "from the API" {
		t.Errorf("the API's own hint must be kept, got %v", err)
	}
}

func TestCloudCommandSkipsDomain(t *testing.T) {
	root := &cobra.Command{Use: "kool"}
	cloud := &cobra.Command{Use: "cloud"}
	db := NewCloudDBCommand()
	other := &cobra.Command{Use: "status"}
	root.AddCommand(cloud)
	cloud.AddCommand(db, other)

	list, _, err := root.Find([]string{"cloud", "db", "list"})
	if err != nil {
		t.Fatal(err)
	}

	if !cloudCommandSkipsDomain(list) || !cloudCommandSkipsDomain(db) {
		t.Error("the db commands need no domain")
	}

	if cloudCommandSkipsDomain(other) {
		t.Error("other cloud commands still need a domain")
	}
}

func TestCloudDBSecretFieldJSON(t *testing.T) {
	secret, raw := testDBSecret()

	for field, expected := range map[string]string{
		"password": `{"password":"` + testDBPassword + `"}`,
		"port":     `{"port":3306}`,
		"host":     `{"host":"db.ns.svc"}`,
	} {
		t.Run(field, func(t *testing.T) {
			cmd, sh := fakeDBSecret(&fakeDatabasesAPI{secret: secret, secretRaw: raw}, field)
			sh.MockIsJSONOutput = true

			if err := cmd.Execute([]string{"db-orders"}); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(sh.OutLines) != 1 || sh.OutLines[0] != expected {
				t.Errorf("expected one JSON object with the %s alone on stdout", field)
			}
		})
	}
}

func TestCloudDBOldPanel(t *testing.T) {
	oldPanel := func() error {
		return &api.ErrAPI{Status: 404, Message: "The route api/db/x/secret could not be found."}
	}

	secretCmd, _ := fakeDBSecret(&fakeDatabasesAPI{err: oldPanel()}, "")
	list, _, _ := fakeDBList(&fakeDatabasesAPI{err: oldPanel()})

	for command, err := range map[string]error{
		"secret": secretCmd.Execute([]string{"db-orders"}),
		"list":   list.Execute(nil),
	} {
		var apiErr *api.ErrAPI
		if !errors.As(err, &apiErr) {
			t.Fatalf("%s: expected an API error, got %v", command, err)
		}

		if apiErr.Message != "this Kool.dev Cloud version doesn't support 'kool cloud db "+command+"' yet" ||
			strings.Contains(apiErr.Error(), "not found") || apiErr.Hint == "" {
			t.Errorf("%s: unexpected error %q (hint %q)", command, apiErr.Message, apiErr.Hint)
		}
	}

	// A miss on a panel that has the endpoints keeps its own message
	notFound, _ := fakeDBSecret(&fakeDatabasesAPI{err: &api.ErrAPI{Status: 404, Message: "Database \"x\" not found in team \"T\".", Code: "database_not_found"}}, "")

	var apiErr *api.ErrAPI
	if err := notFound.Execute([]string{"x"}); !errors.As(err, &apiErr) || !strings.Contains(apiErr.Message, "not found in team") {
		t.Errorf("a coded 404 must keep its message, got %v", err)
	}
}
