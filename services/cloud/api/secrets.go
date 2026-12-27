package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/url"
)

// Secret is one secret of an environment: its name and when it was last set.
// Kool.dev Cloud never returns a value.
type Secret struct {
	Name      string `json:"name"`
	UpdatedAt string `json:"updated_at"`
}

// What the running environment needs before it sees its secrets as they are
// now, as every answer about secrets says in "pending"
const (
	SecretsPendingNone        = "none"
	SecretsPendingFirstDeploy = "first_deploy"
	SecretsPendingRestart     = "restart"
	SecretsPendingRedeploy    = "redeploy"
)

// SecretList is what GET environments/{environment}/secrets returns
type SecretList struct {
	Secrets []Secret `json:"secrets"`
	Pending string   `json:"pending"`
}

// SecretChange is the answer to setting or removing a secret
type SecretChange struct {
	Name    string `json:"name"`
	Created bool   `json:"created"`
	Pending string `json:"pending"`
}

// Secrets calls the secrets endpoints of an environment, named by its id or
// its domain
type Secrets struct {
	// newEndpoint builds the endpoint for each call; tests swap it
	newEndpoint func(method string) Endpoint
}

// NewSecrets creates a caller for the secrets endpoints
func NewSecrets() *Secrets {
	return &Secrets{newEndpoint: func(method string) Endpoint {
		return NewDefaultEndpoint(method)
	}}
}

// List lists the names of the environment's secrets. Raw is the answer as the
// API sent it, for --json.
func (s *Secrets) List(ctx context.Context, environment string) (*SecretList, json.RawMessage, error) {
	list := &SecretList{}
	raw, err := s.call(ctx, "GET", environment, "", nil, list)
	return list, raw, err
}

// Set creates or replaces a secret
func (s *Secrets) Set(ctx context.Context, environment, name, value string) (*SecretChange, json.RawMessage, error) {
	body, err := json.Marshal(map[string]string{"value": value})
	if err != nil {
		return nil, nil, err
	}

	change := &SecretChange{}
	raw, err := s.call(ctx, "PUT", environment, name, body, change)
	return change, raw, err
}

// Remove removes a secret
func (s *Secrets) Remove(ctx context.Context, environment, name string) (*SecretChange, json.RawMessage, error) {
	change := &SecretChange{}
	raw, err := s.call(ctx, "DELETE", environment, name, nil, change)
	return change, raw, err
}

func (s *Secrets) call(ctx context.Context, method, environment, name string, body []byte, into any) (raw json.RawMessage, err error) {
	path := fmt.Sprintf("environments/%s/secrets", url.PathEscape(environment))
	if name != "" {
		path += "/" + url.PathEscape(name)
	}

	e := s.newEndpoint(method)
	e.SetPath(path)
	e.SetContext(ctx)
	if body != nil {
		e.SetContentType("application/json")
		e.SetRawBody(bytes.NewReader(body))
	}

	raw = json.RawMessage{}
	e.SetResponseReceiver(&raw)
	if err = e.DoCall(); err != nil {
		return nil, err
	}

	if err = json.Unmarshal(raw, into); err != nil {
		return nil, fmt.Errorf("unexpected answer about secrets from Kool.dev Cloud: %v", err)
	}

	return raw, nil
}
