package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// TunnelStatusStarting is a tunnel session whose target is not ready yet
const TunnelStatusStarting = "starting"

// TunnelStatusReady is a tunnel session ready to be connected to
const TunnelStatusReady = "ready"

// TunnelOpenRequest is the body to open a tunnel session: either a service
// of an environment (Domain + Service) or a database, by id (DatabaseID) or
// by name (Database)
type TunnelOpenRequest struct {
	Domain     string `json:"domain,omitempty"`
	Service    string `json:"service,omitempty"`
	Port       int    `json:"port,omitempty"`
	Cluster    string `json:"cluster,omitempty"`
	DatabaseID int64  `json:"database_id,omitempty"`
	Database   string `json:"database,omitempty"`
}

// IsDatabase tells whether the request is a tunnel to a database
func (r TunnelOpenRequest) IsDatabase() bool {
	return r.DatabaseID != 0 || r.Database != ""
}

// TunnelSession is a tunnel session, as the open and refresh endpoints
// return it
type TunnelSession struct {
	ID           string            `json:"id"`
	Status       string            `json:"status"`
	ExpiresAt    string            `json:"expires_at"`
	PingInterval int               `json:"ping_interval"`
	Target       TunnelTarget      `json:"target"`
	Connection   *TunnelConnection `json:"connection"`
	Kube         *TunnelKube       `json:"kube"`
}

// TunnelTarget is what the tunnel reaches: a service or a database
type TunnelTarget struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	Engine     string `json:"engine"`
	RemotePort int    `json:"remote_port"`
}

// TunnelConnection holds the credentials of a database target; nil for
// any other service
type TunnelConnection struct {
	Scheme   string `json:"scheme"`
	Username string `json:"username"`
	Password string `json:"password"`
	Database string `json:"database"`
}

// TunnelKube is how to reach the target pod through the cluster API; nil
// until the target pod is ready. Port is the port on the pod.
type TunnelKube struct {
	Server         string `json:"server"`
	CA             string `json:"ca"`
	Token          string `json:"token"`
	TokenExpiresAt string `json:"token_expires_at"`
	Namespace      string `json:"namespace"`
	Pod            string `json:"pod"`
	Port           int    `json:"port"`
}

// Tunnels calls the tunnel session endpoints
type Tunnels struct {
	// newEndpoint builds the endpoint for each call; tests swap it
	newEndpoint func(method string) Endpoint
}

// NewTunnels creates a caller for the tunnel session endpoints
func NewTunnels() *Tunnels {
	return &Tunnels{newEndpoint: func(method string) Endpoint {
		return NewDefaultEndpoint(method)
	}}
}

// Open opens a tunnel session (POST tunnel)
func (t *Tunnels) Open(ctx context.Context, req TunnelOpenRequest) (session *TunnelSession, err error) {
	var body []byte

	if body, err = json.Marshal(req); err != nil {
		return
	}

	e := t.newEndpoint("POST")
	e.SetPath("tunnel")
	e.SetContext(ctx)
	e.SetContentType("application/json")
	e.SetRawBody(bytes.NewReader(body))

	session = &TunnelSession{}
	e.SetResponseReceiver(session)
	if err = e.DoCall(); err != nil {
		session = nil
	}

	return
}

// Refresh keeps a tunnel session alive, and tells its readiness and the
// latest credentials to reach its target (POST tunnel/{id}/refresh)
func (t *Tunnels) Refresh(ctx context.Context, id string) (session *TunnelSession, err error) {
	e := t.newEndpoint("POST")
	e.SetPath(fmt.Sprintf("tunnel/%s/refresh", url.PathEscape(id)))
	e.SetContext(ctx)

	session = &TunnelSession{}
	e.SetResponseReceiver(session)
	if err = e.DoCall(); err != nil {
		session = nil
	}

	return
}

// Close closes a tunnel session, revoking its access (DELETE tunnel/{id})
func (t *Tunnels) Close(ctx context.Context, id string) error {
	e := t.newEndpoint("DELETE")
	e.SetPath(fmt.Sprintf("tunnel/%s", url.PathEscape(id)))
	e.SetContext(ctx)
	e.SetResponseReceiver(&struct{}{})

	return e.DoCall()
}
