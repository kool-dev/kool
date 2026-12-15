package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// Database kinds, as GET db/list and db/{id}/secret return them
const (
	// DatabaseKindManaged is a database Kool.dev Cloud runs in a cluster
	// for the team
	DatabaseKindManaged = "managed"
	// DatabaseKindShared is the database of one service of an environment,
	// on a shared database server
	DatabaseKindShared = "shared"
)

// databaseErrorHints say what to do for the database error codes of
// Kool.dev Cloud
var databaseErrorHints = map[string]string{
	"database_not_found":      "Run 'kool cloud db list' to see the databases this API token reaches.",
	"database_name_ambiguous": "Pass the id instead: 'kool cloud db list' shows each database's id.",
}

// DatabaseErrorHint says what to do for a database error code of Kool.dev
// Cloud; empty for any other code
func DatabaseErrorHint(code string) string {
	return databaseErrorHints[code]
}

// Database is one row of GET db/list
type Database struct {
	ID            int64  `json:"id"`
	Kind          string `json:"kind"`
	Name          string `json:"name"`
	Engine        string `json:"engine"`
	Version       string `json:"version"`
	VersionTrack  string `json:"version_track"`
	Status        string `json:"status"`
	ClusterID     int64  `json:"cluster_id"`
	Cluster       string `json:"cluster"`
	Environment   string `json:"environment"`
	Service       string `json:"service"`
	VolumeSize    string `json:"volume_size"`
	TunnelCommand string `json:"tunnel_command"`
	CreatedAt     string `json:"created_at"`
}

// DatabaseSecret is what GET db/{id}/secret returns: the credentials an
// application connects with. Host is the address inside the cluster.
// Password and URL are empty when the engine has no application user (Note
// says why).
type DatabaseSecret struct {
	ID       int64  `json:"id"`
	Kind     string `json:"kind"`
	Name     string `json:"name"`
	Engine   string `json:"engine"`
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Database string `json:"database"`
	Username string `json:"username"`
	Password string `json:"password"`
	URL      string `json:"url"`
	Note     string `json:"note"`
}

// Databases calls the database endpoints
type Databases struct {
	// newEndpoint builds the endpoint for each call; tests swap it
	newEndpoint func(method string) Endpoint
}

// NewDatabases creates a caller for the database endpoints
func NewDatabases() *Databases {
	return &Databases{newEndpoint: func(method string) Endpoint {
		return NewDefaultEndpoint(method)
	}}
}

// List lists the databases the token reaches (GET db/list). Raw holds each
// row as the API sent it, for --json.
func (d *Databases) List(ctx context.Context) (rows []Database, raw []json.RawMessage, err error) {
	e := d.newEndpoint("GET")
	e.SetPath("db/list")
	e.SetContext(ctx)

	raw = []json.RawMessage{}
	e.SetResponseReceiver(&raw)
	if err = e.DoCall(); err != nil {
		return nil, nil, err
	}

	rows = make([]Database, len(raw))
	for i, row := range raw {
		if err = json.Unmarshal(row, &rows[i]); err != nil {
			return nil, nil, fmt.Errorf("unexpected database row from Kool.dev Cloud: %v", err)
		}
	}

	return
}

// Secret reads the credentials of the database ref: an id or a name (GET
// db/{ref}/secret). Raw is the answer as the API sent it, for --json.
func (d *Databases) Secret(ctx context.Context, ref string) (secret *DatabaseSecret, raw json.RawMessage, err error) {
	e := d.newEndpoint("GET")
	e.SetPath(fmt.Sprintf("db/%s/secret", url.PathEscape(ref)))
	e.SetContext(ctx)

	raw = json.RawMessage{}
	e.SetResponseReceiver(&raw)
	if err = e.DoCall(); err != nil {
		return nil, nil, err
	}

	secret = &DatabaseSecret{}
	if err = json.Unmarshal(raw, secret); err != nil {
		return nil, nil, fmt.Errorf("unexpected database secret from Kool.dev Cloud: %v", err)
	}

	return
}
