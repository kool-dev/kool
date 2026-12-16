package api

import (
	"context"
	"encoding/json"
	"errors"
	"time"
)

// DeviceLogin is the start of a `kool cloud login` device flow (RFC 8628)
type DeviceLogin struct {
	DeviceCode              string `json:"device_code"`
	UserCode                string `json:"user_code"`
	VerificationURI         string `json:"verification_uri"`
	VerificationURIComplete string `json:"verification_uri_complete"`
	ExpiresIn               int    `json:"expires_in"`
	Interval                int    `json:"interval"`
	TokenLifetimeDays       int    `json:"token_lifetime_days"`
}

// LoginToken is what an approved device login receives, once
type LoginToken struct {
	AccessToken string `json:"access_token"`
	TokenType   string `json:"token_type"`
	TokenID     int64  `json:"token_id"`
	TokenName   string `json:"token_name"`
	ExpiresAt   string `json:"expires_at"`
	User        struct {
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
}

// WhoAmI is who a token acts as, and where
type WhoAmI struct {
	User struct {
		ID    int64  `json:"id"`
		Name  string `json:"name"`
		Email string `json:"email"`
	} `json:"user"`
	Token *struct {
		ID          int64    `json:"id"`
		Name        string   `json:"name"`
		Kind        string   `json:"kind"`
		Scope       string   `json:"scope"`
		Permissions []string `json:"permissions"`
		ExpiresAt   *string  `json:"expires_at"`
		LastUsedAt  *string  `json:"last_used_at"`
		Team        *Choice  `json:"team"`
		Project     *Choice  `json:"project"`
		Environment *struct {
			ID     int64  `json:"id"`
			Domain string `json:"domain"`
		} `json:"environment"`
	} `json:"token"`
	Teams []struct {
		ID       int64    `json:"id"`
		Name     string   `json:"name"`
		Role     string   `json:"role"`
		Projects []Choice `json:"projects"`
	} `json:"teams"`
}

// device-flow answers to a poll (RFC 8628 section 3.5)
const (
	DeviceAuthorizationPending = "authorization_pending"
	DeviceSlowDown             = "slow_down"
	DeviceAccessDenied         = "access_denied"
	DeviceExpiredToken         = "expired_token"
)

// Auth calls the login endpoints of Kool.dev Cloud
type Auth struct {
	newEndpoint func(method string) *DefaultEndpoint
}

// NewAuth creates the login API client
func NewAuth() *Auth {
	return &Auth{newEndpoint: NewDefaultEndpoint}
}

// StartLogin starts a device login, naming the computer
func (a *Auth) StartLogin(ctx context.Context, hostname string) (start *DeviceLogin, err error) {
	e := a.newEndpoint("POST")
	e.SetAnonymous()
	e.SetContext(ctx)
	e.SetPath("auth/device")
	e.Body().Set("hostname", hostname)

	start = &DeviceLogin{}
	e.SetResponseReceiver(start)
	if err = e.DoCall(); err != nil {
		start = nil
	}
	return
}

// PollLogin polls a device login once. A pending, slowed down, denied or
// expired login answers with its RFC 8628 code; a token only once approved.
func (a *Auth) PollLogin(ctx context.Context, deviceCode string) (token *LoginToken, code string, interval int, err error) {
	e := a.newEndpoint("POST")
	e.SetAnonymous()
	e.SetContext(ctx)
	e.SetPath("auth/device/token")
	e.Body().Set("device_code", deviceCode)

	token = &LoginToken{}
	e.SetResponseReceiver(token)
	if err = e.DoCall(); err != nil {
		token = nil
		var apiErr *ErrAPI
		if errors.As(err, &apiErr) && apiErr.OAuthError() != "" {
			return nil, apiErr.OAuthError(), apiErr.Interval, nil
		}
	}
	return
}

// WhoAmI asks who token acts as (the command's token when empty), with the
// answer as Kool.dev Cloud sent it, for --json
func (a *Auth) WhoAmI(ctx context.Context, token string) (who *WhoAmI, raw json.RawMessage, err error) {
	e := a.newEndpoint("GET")
	e.SetContext(ctx)
	e.SetPath("auth/whoami")
	if token != "" {
		e.SetToken(token)
	}

	e.SetResponseReceiver(&raw)
	if err = e.DoCall(); err != nil {
		return nil, nil, err
	}

	who = &WhoAmI{}
	if err = json.Unmarshal(raw, who); err != nil {
		return nil, nil, err
	}
	return
}

// RevokeLogin revokes a login token on Kool.dev Cloud (logout). Bounded:
// a panel that never answers does not hang the caller.
func (a *Auth) RevokeLogin(ctx context.Context, token string) error {
	if _, ok := ctx.Deadline(); !ok {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
	}

	e := a.newEndpoint("DELETE")
	e.SetContext(ctx)
	e.SetPath("auth/token")
	e.SetToken(token)

	var ignored json.RawMessage
	e.SetResponseReceiver(&ignored)
	return e.DoCall()
}
