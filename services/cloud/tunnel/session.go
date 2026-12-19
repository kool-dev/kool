package tunnel

import (
	"context"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/redact"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud/api"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Host is the name printed for the local end of a tunnel: a public name
// resolving to 127.0.0.1
const Host = "localhost.kool.cloud"

// MaxDuration is the longest a tunnel session lasts
const MaxDuration = 8 * time.Hour

// minPingInterval and maxPingInterval bound the session's ping interval, so
// a session is always pinged well within the time it is reaped without one
const (
	minPingInterval = 5 * time.Second
	maxPingInterval = 60 * time.Second
)

// loopback is the address tunnels listen on, and the fallback host
const loopback = "127.0.0.1"

// API is the Kool.dev Cloud API for tunnel sessions
type API interface {
	Open(ctx context.Context, req api.TunnelOpenRequest) (*api.TunnelSession, error)
	Refresh(ctx context.Context, id string) (*api.TunnelSession, error)
	Close(ctx context.Context, id string) error
}

// ContextDialer dials a network address, as net.Dialer does
type ContextDialer interface {
	DialContext(ctx context.Context, network, address string) (net.Conn, error)
}

// Resolver looks up the addresses of a host name
type Resolver func(ctx context.Context, host string) ([]string, error)

// Options configure a tunnel run
type Options struct {
	// Request is what to open a tunnel to
	Request api.TunnelOpenRequest
	// LocalPort is the port to listen on at 127.0.0.1; 0 picks a free one
	LocalPort int
	// ShowPassword prints the database password instead of masking it
	ShowPassword bool
	// JSON prints the connection details as one JSON object on Out, and
	// everything else on Err
	JSON bool

	// Out gets the connection details; Err the progress and notes
	Out, Err io.Writer
	// Animate shows a spinner on Err while the tunnel opens, in place of
	// its "Opening a tunnel" and "Waiting for the target" lines; for a
	// terminal only (ui.AnimationEnabled). It ends before the connection
	// details are printed.
	Animate bool

	API       API
	Forwarder Forwarder
	// Dialer probes the cluster API address before connecting
	Dialer ContextDialer
	// Resolve checks whether Host resolves to 127.0.0.1
	Resolve Resolver
	// Clock tells the time the session's maximum duration is enforced by
	Clock Clock
	// Proxy tells the proxy for a request, as http.ProxyFromEnvironment
	// (the default) does; the reachability probe is skipped through one
	Proxy func(*http.Request) (*url.URL, error)
	// Verbose prints details, such as the probe being skipped
	Verbose bool
	// MaxDuration is the longest a tunnel stays open (8h), whatever the
	// session tells
	MaxDuration time.Duration

	// PollInterval is how often a starting session is polled (2s)
	PollInterval time.Duration
	// StartTimeout bounds the wait for a starting session (3min)
	StartTimeout time.Duration
	// ProbeTimeout bounds the cluster API reachability probe (5s)
	ProbeTimeout time.Duration
	// CloseTimeout bounds closing the session on the way out (5s)
	CloseTimeout time.Duration
	// PingInterval overrides the session's ping interval, when set
	PingInterval time.Duration
	// ReconnectDelay is the first wait between reconnection attempts (1s),
	// doubling up to MaxReconnectDelay (15s)
	ReconnectDelay, MaxReconnectDelay time.Duration
	// ForwardWait bounds how long a local connection waits for the
	// connection to the pod to come back (30s)
	ForwardWait time.Duration
}

func (o *Options) defaults() {
	if o.Out == nil {
		o.Out = io.Discard
	}
	if o.Err == nil {
		o.Err = io.Discard
	}
	if o.Dialer == nil {
		o.Dialer = &net.Dialer{}
	}
	if o.Resolve == nil {
		o.Resolve = net.DefaultResolver.LookupHost
	}
	if o.Clock == nil {
		o.Clock = realClock{}
	}
	if o.Proxy == nil {
		o.Proxy = http.ProxyFromEnvironment
	}
	setDefault(&o.MaxDuration, MaxDuration)
	setDefault(&o.PollInterval, 2*time.Second)
	setDefault(&o.StartTimeout, 3*time.Minute)
	setDefault(&o.ProbeTimeout, 5*time.Second)
	setDefault(&o.CloseTimeout, 5*time.Second)
	setDefault(&o.ReconnectDelay, time.Second)
	setDefault(&o.MaxReconnectDelay, 15*time.Second)
	setDefault(&o.ForwardWait, 30*time.Second)
}

func setDefault(d *time.Duration, value time.Duration) {
	if *d <= 0 {
		*d = value
	}
}

// Clock tells the time, and when a duration has passed
type Clock interface {
	Now() time.Time
	After(d time.Duration) <-chan time.Time
}

type realClock struct{}

func (realClock) Now() time.Time { return time.Now() }

func (realClock) After(d time.Duration) <-chan time.Time { return time.After(d) }

// ErrSessionEnded is a tunnel session the API no longer keeps open
var ErrSessionEnded = errors.New("the tunnel session ended")

// ErrSessionExpired is a tunnel session that reached its maximum duration
var ErrSessionExpired = errors.New("the tunnel session reached its maximum duration")

// expiredError is a tunnel closed at its session's maximum duration
type expiredError struct {
	duration time.Duration
}

func (e *expiredError) Error() string {
	limit := ""
	if hours := e.duration.Round(time.Hour); hours >= time.Hour {
		limit = fmt.Sprintf(" (%dh)", int(hours.Hours()))
	}

	return fmt.Sprintf("The tunnel reached its maximum duration%s; run the command again to reopen it.", limit)
}

func (e *expiredError) Is(target error) bool { return target == ErrSessionExpired }

// runner holds the state of one tunnel run
type runner struct {
	o       Options
	session *api.TunnelSession
	target  Target

	// openedAt is when the session was opened
	openedAt time.Time
	// deadline is when the tunnel closes: the session's end, at most
	// MaxDuration after the opening
	deadline time.Time
	// notFounds counts the 404s in a row from refresh
	notFounds int

	// stop stops serving: no more local connections, the listener and
	// the connection to the pod closed. Safe to call more than once.
	stop func()

	// outMu guards secrets, wait and the writes to Err, as local
	// connections are handled concurrently
	outMu sync.Mutex
	// wait is the spinner shown while the tunnel opens (Animate); nil once
	// it ended, or without one
	wait *ui.Step
	// secrets are the credentials seen, never to show up in an error
	secrets []string

	mu        sync.Mutex
	connected bool
	gen       int
	changed   chan struct{}
}

// Run opens a tunnel session and serves it on a local port until ctx is
// done (then it closes the session and returns nil) or the session ends
func Run(ctx context.Context, o Options) (err error) {
	o.defaults()

	listener, err := net.Listen("tcp", net.JoinHostPort(loopback, strconv.Itoa(o.LocalPort)))
	if err != nil {
		return fmt.Errorf("can't listen on %s:%d: %v", loopback, o.LocalPort, err)
	}

	r := &runner{o: o, changed: make(chan struct{})}

	serving, stopServing := context.WithCancel(ctx)
	var stopOnce sync.Once
	r.stop = func() {
		stopOnce.Do(func() {
			stopServing()
			_ = listener.Close()
			_ = o.Forwarder.Close()
		})
	}
	// whatever ends the run, nothing is left open
	defer r.stop()

	defer func() {
		if err != nil {
			err = r.safeError(err)
		}
	}()

	// the spinner ends before the connection details, and on every way
	// out: on a failure, with a line telling what could not open
	r.startWait("Opening a tunnel to " + describeRequest(o.Request))
	defer func() {
		if err != nil && ctx.Err() == nil {
			r.failWait("Could not open a tunnel to " + describeRequest(o.Request))
		}
		r.endWait()
	}()

	if err = r.open(ctx); err != nil {
		if ctx.Err() != nil {
			return nil
		}
		return openError(err, o.Request)
	}
	if ctx.Err() != nil {
		// Ctrl-C while opening: the session was opened all the same
		r.closeSession()
		return nil
	}

	lost, err := r.start(ctx)
	if err != nil {
		if ctx.Err() != nil {
			r.stop()
			r.closeSession()
			return nil
		}
		r.stop()
		if !errors.Is(err, ErrSessionEnded) {
			r.closeSession()
		}
		return
	}

	r.endWait()
	r.printReady(ctx, listener.Addr().(*net.TCPAddr).Port)

	go r.accept(serving, listener)

	return r.serve(ctx, lost)
}

// open opens the session. A Ctrl-C while the request is on its way lets it
// finish for a while longer, so the session it opens can be closed rather
// than left behind.
func (r *runner) open(ctx context.Context) (err error) {
	openCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()

	stopAfter := context.AfterFunc(ctx, func() {
		time.AfterFunc(r.o.CloseTimeout, cancel)
	})
	defer stopAfter()

	if r.session, err = r.o.API.Open(openCtx, r.o.Request); err != nil {
		return
	}

	r.openedAt = r.o.Clock.Now()
	r.deadline = r.openedAt.Add(r.o.MaxDuration)
	r.learn(r.session)

	return nil
}

// start waits for the session to be ready, checks its target and opens the
// connection to the pod
func (r *runner) start(ctx context.Context) (lost <-chan struct{}, err error) {
	if err = r.waitReady(ctx); err != nil {
		return
	}

	if err = validateTarget(r.target); err != nil {
		return
	}

	if err = r.probe(ctx); err != nil {
		return
	}

	return r.connect(ctx, false)
}

// serve keeps the session alive and the connection to the pod up until ctx
// is done or the session ends
func (r *runner) serve(ctx context.Context, lost <-chan struct{}) (err error) {
	// whatever ends serving, nothing is left open
	defer r.stop()

	ping := time.NewTicker(r.pingInterval())
	defer ping.Stop()

	armed := r.deadline
	expiry := r.expiry()

	for {
		// any refresh (a ping or a reconnection) may have brought the
		// deadline closer
		if !r.deadline.Equal(armed) {
			armed = r.deadline
			expiry = r.expiry()
		}

		select {
		case <-ctx.Done():
			r.progress("Closing the tunnel...")
			r.stop()
			r.closeSession()
			return nil

		case <-expiry:
			// a connection already open outlives the revocation of its
			// credentials, so the maximum duration is enforced here too
			r.stop()
			r.closeSession()
			return &expiredError{duration: r.deadline.Sub(r.openedAt)}

		case <-ping.C:
			previous := r.target
			if err = r.refresh(ctx); err != nil {
				if errors.Is(err, ErrSessionEnded) {
					return
				}
				if ctx.Err() == nil {
					r.progress("Couldn't renew the tunnel session (will retry): %v", r.safeError(err))
				}
				continue
			}

			if r.target.samePod(previous) {
				// a new token only matters for the next connection: the
				// current one is already authenticated
				continue
			}

			r.progress("The target pod changed; reconnecting...")
			if lost, err = r.connect(ctx, true); err != nil {
				if ctx.Err() != nil {
					continue
				}
				return r.fail(err)
			}

		case <-lost:
			if ctx.Err() != nil {
				continue
			}
			r.setConnected(false)
			r.progress("Lost the connection to the cluster; reconnecting...")
			if lost, err = r.connect(ctx, true); err != nil {
				if ctx.Err() != nil {
					continue
				}
				return r.fail(err)
			}
			r.progress("Reconnected.")
		}
	}
}

// fail stops serving for good on err, closing the session unless it is
// already over
func (r *runner) fail(err error) error {
	r.stop()
	if !errors.Is(err, ErrSessionEnded) {
		r.closeSession()
	}

	return err
}

// expiry is a channel that gets a value at the session's deadline
func (r *runner) expiry() <-chan time.Time {
	wait := r.deadline.Sub(r.o.Clock.Now())
	if wait < 0 {
		wait = 0
	}

	return r.o.Clock.After(wait)
}

// waitReady polls a starting session until it is ready to connect to
func (r *runner) waitReady(ctx context.Context) error {
	if r.ready() {
		return nil
	}

	r.status("Waiting for the target to be ready")

	deadline := time.Now().Add(r.o.StartTimeout)
	for !r.ready() {
		if time.Now().After(deadline) {
			return fmt.Errorf("the tunnel target was not ready after %s; try again in a moment", r.o.StartTimeout)
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(r.o.PollInterval):
		}

		if err := r.refresh(ctx); err != nil {
			if errors.Is(err, ErrSessionEnded) || ctx.Err() != nil {
				return err
			}
			r.progress("Couldn't check the tunnel session (will retry): %v", r.safeError(err))
		}
	}

	return nil
}

func (r *runner) ready() bool {
	return r.session.Status != api.TunnelStatusStarting && r.session.Kube != nil
}

// sessionEndStatuses are the refresh answers that end the session for good:
// it is over, or this token can no longer reach it. A 404 ends it only when
// it comes twice in a row (notFoundLimit). Anything else (network errors,
// 5xx, 429) is retried.
var sessionEndStatuses = map[int]bool{
	http.StatusUnauthorized: true,
	http.StatusForbidden:    true,
	http.StatusGone:         true,
}

// notFoundLimit is how many 404s in a row end the session
const notFoundLimit = 2

// refresh pings the session, taking in its latest state
func (r *runner) refresh(ctx context.Context) error {
	session, err := r.o.API.Refresh(ctx, r.session.ID)
	if err != nil {
		var apiErr *api.ErrAPI
		if !errors.As(err, &apiErr) {
			// no answer at all: nothing to count
			return err
		}

		if apiErr.Status != http.StatusNotFound {
			r.notFounds = 0
		} else if r.notFounds++; r.notFounds >= notFoundLimit {
			return fmt.Errorf("%w: %s", ErrSessionEnded, apiMessage(apiErr))
		}

		if sessionEndStatuses[apiErr.Status] {
			return fmt.Errorf("%w: %s", ErrSessionEnded, apiMessage(apiErr))
		}
		return err
	}
	r.notFounds = 0

	r.session = session
	r.learn(session)

	return nil
}

// learn takes the target, credentials and end of a session
func (r *runner) learn(session *api.TunnelSession) {
	if session.Connection != nil && session.Connection.Password != "" {
		r.addSecret(session.Connection.Password)
	}

	if kube := session.Kube; kube != nil {
		r.addSecret(kube.Token)
		r.target = Target{
			Server:    kube.Server,
			CA:        kube.CA,
			Token:     kube.Token,
			Namespace: kube.Namespace,
			Pod:       kube.Pod,
			Port:      kube.Port,
		}
	}

	// the session's end may bring the deadline closer, never push it past
	// the maximum duration from the opening
	if expiresAt, err := time.Parse(time.RFC3339, session.ExpiresAt); err == nil && expiresAt.Before(r.deadline) {
		r.deadline = expiresAt
	}
}

func (r *runner) addSecret(secret string) {
	if secret == "" {
		return
	}
	r.outMu.Lock()
	defer r.outMu.Unlock()
	for _, known := range r.secrets {
		if known == secret {
			return
		}
	}
	r.secrets = append(r.secrets, secret)
}

// probe checks the cluster API is reachable from here at all, which some
// networks block. Through a proxy, the cluster API is reached by the
// proxy, so there is nothing to probe from here.
func (r *runner) probe(ctx context.Context) error {
	address, err := apiAddress(r.target.Server)
	if err != nil {
		return err
	}

	if serverURL, err := url.Parse(r.target.Server); err == nil {
		if proxy, err := r.o.Proxy(&http.Request{URL: serverURL}); err == nil && proxy != nil {
			r.verbose("[Kool.dev Cloud] A proxy is set for the cluster API (HTTPS_PROXY): skipping the direct reachability probe.")
			return nil
		}
	}

	ctx, cancel := context.WithTimeout(ctx, r.o.ProbeTimeout)
	defer cancel()

	conn, err := r.o.Dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return &unreachableError{address: address}
	}
	_ = conn.Close()

	return nil
}

// apiAddress is the host:port of a cluster API URL
func apiAddress(server string) (string, error) {
	u, err := url.Parse(server)
	if err != nil || u.Hostname() == "" {
		return "", fmt.Errorf("bad cluster API address %q", server)
	}

	port := u.Port()
	if port == "" {
		port = "443"
	}

	return net.JoinHostPort(u.Hostname(), port), nil
}

// unreachableError is a cluster API this network can't reach
type unreachableError struct {
	address string
}

func (e *unreachableError) Error() string {
	_, port, _ := net.SplitHostPort(e.address)

	return fmt.Sprintf("Can't reach the cluster API at %s from this network. Some networks block port %s.", e.address, port)
}

// connect (re)opens the connection to the pod. On a reconnect it refreshes
// the session first, for fresh credentials and the current pod, and keeps
// trying until it works, the session ends or ctx is done. A target that
// fails validation is never connected to, nor retried.
func (r *runner) connect(ctx context.Context, reconnect bool) (lost <-chan struct{}, err error) {
	var (
		delay    = r.o.ReconnectDelay
		attempts = 0
	)

	for {
		if reconnect || attempts > 0 {
			if err = r.refresh(ctx); err != nil {
				if errors.Is(err, ErrSessionEnded) || ctx.Err() != nil {
					return nil, err
				}
			} else if !r.ready() {
				err = errors.New("the tunnel target is not ready")
			}
		}

		if err == nil {
			if err = validateTarget(r.target); err != nil {
				return nil, err
			}

			if lost, err = r.o.Forwarder.Connect(ctx, r.target); err == nil {
				r.setConnected(true)
				return lost, nil
			}
		}

		if ctx.Err() != nil {
			return nil, ctx.Err()
		}

		attempts++
		if !reconnect && attempts >= 3 {
			return nil, err
		}
		r.progress("Couldn't connect (%v); retrying in %s...", r.safeError(err), delay)

		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(delay):
		}

		if delay *= 2; delay > r.o.MaxReconnectDelay {
			delay = r.o.MaxReconnectDelay
		}
	}
}

func (r *runner) setConnected(connected bool) {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.connected = connected
	if connected {
		r.gen++
	}
	close(r.changed)
	r.changed = make(chan struct{})
}

// waitConnected waits for a connection to the pod newer than after; it
// returns its generation, or false when it doesn't come in time
func (r *runner) waitConnected(ctx context.Context, after int) (int, bool) {
	timeout := time.NewTimer(r.o.ForwardWait)
	defer timeout.Stop()

	for {
		r.mu.Lock()
		connected, gen, changed := r.connected, r.gen, r.changed
		r.mu.Unlock()

		if connected && gen > after {
			return gen, true
		}

		select {
		case <-ctx.Done():
			return 0, false
		case <-timeout.C:
			return 0, false
		case <-changed:
		}
	}
}

// accept serves local connections until the listener closes
func (r *runner) accept(ctx context.Context, listener net.Listener) {
	go func() {
		<-ctx.Done()
		_ = listener.Close()
	}()

	for {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		go r.handle(ctx, conn)
	}
}

// handle forwards one local connection, retrying it once over a new
// connection to the pod when the current one turns out broken
func (r *runner) handle(ctx context.Context, conn net.Conn) {
	defer func() { _ = conn.Close() }()

	gen := 0
	for attempt := 0; attempt < 2; attempt++ {
		var ok bool
		if gen, ok = r.waitConnected(ctx, gen); !ok {
			return
		}

		err := r.o.Forwarder.Forward(conn)
		if err == nil || ctx.Err() != nil {
			return
		}

		if !errors.Is(err, ErrNotConnected) {
			r.progress("Connection error: %v", r.safeError(err))
			return
		}
		// the forwarder dropped the broken connection, which serve()
		// notices and replaces
	}
}

func (r *runner) pingInterval() time.Duration {
	if r.o.PingInterval > 0 {
		return r.o.PingInterval
	}

	interval := time.Duration(r.session.PingInterval) * time.Second
	switch {
	case r.session.PingInterval <= 0:
		return 30 * time.Second
	case interval < minPingInterval:
		return minPingInterval
	case interval > maxPingInterval:
		return maxPingInterval
	}

	return interval
}

// closeSession closes the session, best effort, within CloseTimeout
func (r *runner) closeSession() {
	ctx, cancel := context.WithTimeout(context.Background(), r.o.CloseTimeout)
	defer cancel()

	if err := r.o.API.Close(ctx, r.session.ID); err != nil {
		r.progress("Couldn't close the tunnel session (it expires on its own): %v", r.safeError(err))
	}
}

// verbose prints a line on Err with Verbose only
func (r *runner) verbose(line string) {
	if r.o.Verbose {
		r.progress("%s", line)
	}
}

// progress prints a line of progress on Err, above the spinner while
// there is one
func (r *runner) progress(format string, args ...any) {
	r.outMu.Lock()
	defer r.outMu.Unlock()

	print := func() { _, _ = fmt.Fprintf(r.o.Err, format+"\n", args...) }
	if r.wait != nil {
		r.wait.Above(print)
		return
	}

	print()
}

// startWait starts telling what the tunnel waits for: a spinner saying
// text with Animate, else the line "text..." on Err
func (r *runner) startWait(text string) {
	if r.o.Animate {
		r.outMu.Lock()
		r.wait = ui.StartStep(ui.StepOptions{Out: r.o.Err, Live: r.o.Err, Animate: true, Style: ui.StyleFor(r.o.Err), Symbols: ui.DefaultSymbols()}, text)
		r.outMu.Unlock()
		return
	}

	r.status(text)
}

// status tells what the tunnel waits for now: the spinner's text while
// there is one, else the line "text..." on Err
func (r *runner) status(text string) {
	r.outMu.Lock()
	defer r.outMu.Unlock()

	if r.wait != nil {
		r.wait.SetText(text)
		return
	}

	_, _ = fmt.Fprintf(r.o.Err, "%s...\n", text)
}

// failWait ends the spinner with the line "✗ text"; nothing once it ended
func (r *runner) failWait(text string) {
	r.outMu.Lock()
	wait := r.wait
	r.wait = nil
	r.outMu.Unlock()

	if wait != nil {
		wait.Fail(text)
	}
}

// endWait ends the spinner, leaving no line; it may be called more than
// once
func (r *runner) endWait() {
	r.outMu.Lock()
	wait := r.wait
	r.wait = nil
	r.outMu.Unlock()

	if wait != nil {
		wait.Stop()
	}
}

// safeError strips any credential from an error, so none is ever shown
func (r *runner) safeError(err error) error {
	msg := err.Error()
	r.outMu.Lock()
	for _, secret := range r.secrets {
		msg = strings.ReplaceAll(msg, secret, redact.Placeholder)
	}
	r.outMu.Unlock()
	msg = redactKeepingIDs(msg)

	if msg == err.Error() {
		return err
	}

	return &redactedError{msg: msg, err: err}
}

// clusterIDRe matches the hex id of a pod sandbox or container where the
// cluster's errors name one ("to pod <id>", "for sandbox \"<id>\"")
var clusterIDRe = regexp.MustCompile(`\b(pod|sandbox|container) ("?)([0-9a-f]{64})\b`)

// redactKeepingIDs is redact.Text, but keeping the sandbox and container
// ids the cluster names in its errors, which would otherwise pass for
// tokens. The session's own credentials are replaced before this,
// whatever they look like.
func redactKeepingIDs(msg string) string {
	var ids []string
	msg = clusterIDRe.ReplaceAllStringFunc(msg, func(match string) string {
		m := clusterIDRe.FindStringSubmatch(match)
		ids = append(ids, m[3])
		return fmt.Sprintf("%s %s\x00%d\x00", m[1], m[2], len(ids)-1)
	})

	msg = redact.Text(msg)

	for i, id := range ids {
		msg = strings.Replace(msg, fmt.Sprintf("\x00%d\x00", i), id, 1)
	}

	return msg
}

// redactedError is an error whose message had credentials stripped
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }

func (e *redactedError) Is(target error) bool { return errors.Is(e.err, target) }

func describeRequest(req api.TunnelOpenRequest) string {
	if req.Database != "" {
		return fmt.Sprintf("database %s", req.Database)
	}
	if req.DatabaseID != 0 {
		return fmt.Sprintf("database %d", req.DatabaseID)
	}

	desc := fmt.Sprintf("service %q of %s", req.Service, req.Domain)
	if req.Port != 0 {
		desc = fmt.Sprintf("service %q (port %d) of %s", req.Service, req.Port, req.Domain)
	}

	return desc
}

// apiMessage is the message of an API error
func apiMessage(err *api.ErrAPI) string {
	if msg := strings.TrimSpace(err.Message); msg != "" {
		return msg
	}

	return fmt.Sprintf("HTTP %d", err.Status)
}

// openError explains why a tunnel could not be opened
func openError(err error, req api.TunnelOpenRequest) error {
	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) {
		return fmt.Errorf("can't open the tunnel: %v", err)
	}

	msg := apiMessage(apiErr)

	switch apiErr.Status {
	case http.StatusUnauthorized:
		msg += " - check your KOOL_API_TOKEN."
	case http.StatusForbidden:
		// Only for a 403 that is about the token's permissions and doesn't
		// already say which one it needs
		switch {
		case apiErr.Code != "" || strings.Contains(strings.ToLower(msg), "permission"):
		case req.IsDatabase():
			msg += "\nThe API token needs the 'database' permission to open a tunnel to a database."
		default:
			msg += "\nThe API token needs the 'exec' permission to open a tunnel to a service ('database' for a managed database service)."
		}
	case http.StatusUnprocessableEntity:
		if len(apiErr.Ports) > 0 {
			ports := make([]string, len(apiErr.Ports))
			for i, port := range apiErr.Ports {
				ports[i] = fmt.Sprint(port)
			}
			msg += fmt.Sprintf("\nThe service listens on ports %s: pick one with --port, e.g. --port %s.", strings.Join(ports, ", "), ports[0])
		}
	case http.StatusTooManyRequests:
		msg += "\nClose another tunnel of your team, or wait for one to expire, and try again."
	}

	if hint := api.DatabaseErrorHint(apiErr.Code); hint != "" && strings.TrimSpace(apiErr.Hint) == "" {
		msg += "\n" + hint
	}

	return &apiError{msg: msg, err: apiErr}
}

// apiError is an API error, explained
type apiError struct {
	msg string
	err *api.ErrAPI
}

func (e *apiError) Error() string { return e.msg }

func (e *apiError) Unwrap() error { return e.err }
