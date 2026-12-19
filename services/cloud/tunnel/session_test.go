package tunnel

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"kool-dev/kool/core/ui"
	"kool-dev/kool/services/cloud/api"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

const (
	testToken    = "eyJhbGciOiJSUzI1NiJ9.kubeTokenAbc123XyZ.signatureQwErTy789"
	testToken2   = "eyJhbGciOiJSUzI1NiJ9.kubeTokenDef456UvW.signatureAsDfGh012"
	testPassword = "s3cr3t-Db-Pass"
	testServer   = "https://cluster.example.com:6443"
)

// fakePanel is a fake Kool.dev Cloud API for tunnel sessions
type fakePanel struct {
	mu sync.Mutex

	// openStatus/openBody answer the open call instead of a session
	openStatus int
	openBody   string

	// startingRefreshes is how many refreshes still answer "starting"
	startingRefreshes int
	// openReady opens the session ready, with kube, right away
	openReady bool
	// goneAfter answers 410 once that many refreshes were answered (0: never)
	goneAfter int

	pod, token string
	expiresAt  string
	// server and ca are the cluster API handed out
	server, ca string
	// refreshAnswer, when set, answers the n-th refresh with an error
	// status and body instead of the session (status 0: the session)
	refreshAnswer func(n int) (int, string)
	// openGate, when set, holds the open answer until it is closed
	openGate   chan struct{}
	connection *api.TunnelConnection
	target     api.TunnelTarget

	opens, refreshes, deletes int
	openBodies                []map[string]any
}

func newFakePanel() *fakePanel {
	return &fakePanel{
		openReady: true,
		pod:       "pod-1",
		token:     testToken,
		expiresAt: "2030-01-01T08:00:00Z",
		server:    testServer,
		ca:        testCA,
		connection: &api.TunnelConnection{
			Scheme: "mysql", Username: "app", Password: testPassword, Database: "app",
		},
		target: api.TunnelTarget{Kind: "database", Name: "database", Engine: "mysql", RemotePort: 3306},
	}
}

func (p *fakePanel) set(f func(p *fakePanel)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	f(p)
}

func (p *fakePanel) counts() (opens, refreshes, deletes int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.opens, p.refreshes, p.deletes
}

func (p *fakePanel) session(ready bool) api.TunnelSession {
	session := api.TunnelSession{
		ID:           "sess-1",
		Status:       api.TunnelStatusStarting,
		ExpiresAt:    p.expiresAt,
		PingInterval: 30,
		Target:       p.target,
		Connection:   p.connection,
	}

	if ready {
		session.Status = api.TunnelStatusReady
		session.Kube = &api.TunnelKube{
			Server: p.server, CA: p.ca, Token: p.token, TokenExpiresAt: "2030-01-01T01:00:00Z",
			Namespace: "ns", Pod: p.pod, Port: 3306,
		}
	}

	return session
}

func (p *fakePanel) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method == "POST" && r.URL.Path == "/tunnel" && p.openGate != nil {
		<-p.openGate
	}

	p.mu.Lock()
	defer p.mu.Unlock()

	w.Header().Set("Content-Type", "application/json")

	switch {
	case r.Method == "POST" && r.URL.Path == "/tunnel":
		p.opens++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		p.openBodies = append(p.openBodies, body)
		if p.openStatus != 0 {
			w.WriteHeader(p.openStatus)
			_, _ = io.WriteString(w, p.openBody)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_ = json.NewEncoder(w).Encode(p.session(p.openReady))

	case r.Method == "POST" && r.URL.Path == "/tunnel/sess-1/refresh":
		p.refreshes++
		if p.goneAfter > 0 && p.refreshes > p.goneAfter {
			w.WriteHeader(http.StatusGone)
			_, _ = io.WriteString(w, `{"message":"The tunnel session expired."}`)
			return
		}
		if p.refreshAnswer != nil {
			if status, body := p.refreshAnswer(p.refreshes); status != 0 {
				w.WriteHeader(status)
				_, _ = io.WriteString(w, body)
				return
			}
		}
		ready := p.startingRefreshes <= 0
		p.startingRefreshes--
		_ = json.NewEncoder(w).Encode(p.session(ready))

	case r.Method == "DELETE" && r.URL.Path == "/tunnel/sess-1":
		p.deletes++
		w.WriteHeader(http.StatusNoContent)

	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"message":"Not found."}`)
	}
}

// fakeForwarder answers each local connection with the generation of the
// connection to the pod and the pod it reaches
type fakeForwarder struct {
	mu         sync.Mutex
	targets    []Target
	lost       chan struct{}
	connectErr error
	connected  chan Target
	closed     bool
}

func newFakeForwarder() *fakeForwarder {
	return &fakeForwarder{connected: make(chan Target, 100)}
}

func (f *fakeForwarder) Connect(_ context.Context, target Target) (<-chan struct{}, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	if f.connectErr != nil {
		return nil, f.connectErr
	}

	f.targets = append(f.targets, target)
	f.lost = make(chan struct{})
	f.connected <- target

	return f.lost, nil
}

func (f *fakeForwarder) Forward(conn net.Conn) error {
	f.mu.Lock()
	gen, target := len(f.targets), f.targets[len(f.targets)-1]
	f.mu.Unlock()

	_, err := fmt.Fprintf(conn, "gen %d pod %s\n", gen, target.Pod)
	return err
}

func (f *fakeForwarder) Close() error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
	return nil
}

// drop loses the current connection to the pod
func (f *fakeForwarder) drop() {
	f.mu.Lock()
	defer f.mu.Unlock()
	close(f.lost)
}

func (f *fakeForwarder) connects() []Target {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]Target(nil), f.targets...)
}

func (f *fakeForwarder) waitConnect(t *testing.T) Target {
	t.Helper()
	select {
	case target := <-f.connected:
		return target
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for a connection to the pod")
	}
	return Target{}
}

type okDialer struct {
	mu        sync.Mutex
	addresses []string
}

func (d *okDialer) DialContext(_ context.Context, _, address string) (net.Conn, error) {
	d.mu.Lock()
	d.addresses = append(d.addresses, address)
	d.mu.Unlock()

	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

type failDialer struct{}

func (failDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	return nil, errors.New("i/o timeout")
}

func resolvesLoopback(context.Context, string) ([]string, error) {
	return []string{"127.0.0.1"}, nil
}

// syncBuffer is a buffer safe to read while the tunnel writes to it
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) waitFor(t *testing.T, s string) string {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if out := b.String(); strings.Contains(out, s) {
			return out
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %q; got %q", s, b.String())
	return ""
}

// harness runs a tunnel against a fake panel and a fake forwarder
type harness struct {
	panel     *fakePanel
	forwarder *fakeForwarder
	dialer    *okDialer
	out, err  *syncBuffer
	options   Options

	cancel context.CancelFunc
	done   chan error
}

func newHarness(t *testing.T) *harness {
	t.Helper()

	h := &harness{
		panel:     newFakePanel(),
		forwarder: newFakeForwarder(),
		dialer:    &okDialer{},
		out:       &syncBuffer{},
		err:       &syncBuffer{},
	}

	server := httptest.NewServer(h.panel)
	t.Cleanup(server.Close)

	api.SetBaseURL(server.URL)
	t.Cleanup(func() { api.SetBaseURL("https://kool.dev/api") })
	t.Setenv("KOOL_API_TOKEN", "api-token")
	t.Setenv("KOOL_VERBOSE", "")

	h.options = Options{
		Request:        api.TunnelOpenRequest{Domain: "app.example.com", Service: "database"},
		API:            api.NewTunnels(),
		Forwarder:      h.forwarder,
		Dialer:         h.dialer,
		Resolve:        resolvesLoopback,
		PollInterval:   5 * time.Millisecond,
		PingInterval:   time.Hour,
		ReconnectDelay: 5 * time.Millisecond,
		ForwardWait:    5 * time.Second,
	}

	return h
}

func (h *harness) start() {
	h.options.Out, h.options.Err = h.out, h.err

	var ctx context.Context
	ctx, h.cancel = context.WithCancel(context.Background())
	h.done = make(chan error, 1)

	go func() { h.done <- Run(ctx, h.options) }()
}

func (h *harness) wait(t *testing.T) error {
	t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for the tunnel to end")
	}
	return nil
}

// stop is Ctrl-C
func (h *harness) stop(t *testing.T) error {
	t.Helper()
	h.cancel()
	return h.wait(t)
}

var portRe = regexp.MustCompile(`(?:localhost\.kool\.cloud|127\.0\.0\.1):(\d+)`)

func localPort(t *testing.T, out string) int {
	t.Helper()
	m := portRe.FindStringSubmatch(out)
	if m == nil {
		t.Fatalf("no local address in %q", out)
	}
	port, _ := strconv.Atoi(m[1])
	return port
}

// roundTrip connects to the local port and reads the forwarder's answer
func roundTrip(t *testing.T, port int) string {
	t.Helper()
	conn, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 2*time.Second)
	if err != nil {
		t.Fatalf("can't connect to the tunnel: %v", err)
	}
	defer func() { _ = conn.Close() }()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))

	line, err := bufio.NewReader(conn).ReadString('\n')
	if err != nil {
		t.Fatalf("no answer through the tunnel: %v", err)
	}
	return strings.TrimSpace(line)
}

func TestRunPollsStartingSessionUntilReady(t *testing.T) {
	h := newHarness(t)
	h.panel.openReady = false
	h.panel.startingRefreshes = 2
	h.start()

	out := h.out.waitFor(t, "Ctrl-C closes it.")
	_, refreshes, _ := h.panel.counts()
	if refreshes != 3 {
		t.Errorf("expected 3 refreshes (2 starting, then ready), got %d", refreshes)
	}

	target := h.forwarder.connects()[0]
	if target.Server != testServer || target.Token != testToken || target.Namespace != "ns" || target.Pod != "pod-1" || target.Port != 3306 || target.CA != testCA {
		t.Errorf("unexpected target: %+v", target)
	}

	if !strings.Contains(h.err.String(), "Waiting for the target to be ready") {
		t.Errorf("expected a waiting note, got %q", h.err.String())
	}

	if answer := roundTrip(t, localPort(t, out)); answer != "gen 1 pod pod-1" {
		t.Errorf("unexpected answer through the tunnel: %q", answer)
	}

	if err := h.stop(t); err != nil {
		t.Errorf("Ctrl-C must end without error, got %v", err)
	}
}

func TestRunStartTimeout(t *testing.T) {
	h := newHarness(t)
	h.panel.openReady = false
	h.panel.startingRefreshes = 1 << 30
	h.options.StartTimeout = 50 * time.Millisecond
	h.start()

	err := h.wait(t)
	if err == nil || !strings.Contains(err.Error(), "not ready after") {
		t.Errorf("expected a start timeout error, got %v", err)
	}

	if _, _, deletes := h.panel.counts(); deletes != 1 {
		t.Errorf("expected the session to be closed, got %d deletes", deletes)
	}
}

func TestRunCtrlCClosesSession(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	if err := h.stop(t); err != nil {
		t.Errorf("expected no error on Ctrl-C, got %v", err)
	}

	if _, _, deletes := h.panel.counts(); deletes != 1 {
		t.Errorf("expected one DELETE on Ctrl-C, got %d", deletes)
	}

	if !h.forwarder.closed {
		t.Error("expected the forwarder to be closed")
	}
}

func TestRunReconnectKeepsLocalPort(t *testing.T) {
	h := newHarness(t)
	h.options.JSON = true
	h.start()

	out := h.out.waitFor(t, "\n")
	port := localPort(t, out)
	h.forwarder.waitConnect(t)

	if answer := roundTrip(t, port); answer != "gen 1 pod pod-1" {
		t.Fatalf("unexpected answer: %q", answer)
	}

	// the pod is replaced, with a new token: the connection drops
	h.panel.set(func(p *fakePanel) { p.pod, p.token = "pod-2", testToken2 })
	h.forwarder.drop()

	target := h.forwarder.waitConnect(t)
	if target.Pod != "pod-2" || target.Token != testToken2 {
		t.Errorf("expected the reconnection to use the refreshed pod and token, got %+v", target)
	}

	if answer := roundTrip(t, port); answer != "gen 2 pod pod-2" {
		t.Errorf("expected the same local port to reach the new connection, got %q", answer)
	}

	h.err.waitFor(t, "Reconnected.")

	if err := h.stop(t); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRunPingPicksUpNewPod(t *testing.T) {
	h := newHarness(t)
	h.options.PingInterval = 10 * time.Millisecond
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")
	h.forwarder.waitConnect(t)

	// a new token alone is kept for the next connection
	h.panel.set(func(p *fakePanel) { p.token = testToken2 })
	_, before, _ := h.panel.counts()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, refreshes, _ := h.panel.counts(); refreshes > before+2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected the session to be pinged")
		}
		time.Sleep(5 * time.Millisecond)
	}
	if n := len(h.forwarder.connects()); n != 1 {
		t.Errorf("a new token alone must not reconnect, got %d connects", n)
	}

	// a new pod is reconnected to
	h.panel.set(func(p *fakePanel) { p.pod = "pod-2" })
	if target := h.forwarder.waitConnect(t); target.Pod != "pod-2" || target.Token != testToken2 {
		t.Errorf("unexpected target after the pod changed: %+v", target)
	}

	if err := h.stop(t); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRunSessionGone(t *testing.T) {
	h := newHarness(t)
	h.options.PingInterval = 10 * time.Millisecond
	h.panel.goneAfter = 1
	h.start()

	err := h.wait(t)
	if err == nil || !strings.Contains(err.Error(), "The tunnel session expired.") || !errors.Is(err, ErrSessionEnded) {
		t.Errorf("expected the session end reason, got %v", err)
	}

	if _, _, deletes := h.panel.counts(); deletes != 0 {
		t.Errorf("an ended session needs no DELETE, got %d", deletes)
	}
}

func TestRunUnreachableClusterAPI(t *testing.T) {
	h := newHarness(t)
	h.options.Dialer = failDialer{}
	h.start()

	err := h.wait(t)
	expected := "Can't reach the cluster API at cluster.example.com:6443 from this network. Some networks block port 6443."
	if err == nil || err.Error() != expected {
		t.Errorf("expected %q, got %v", expected, err)
	}

	if _, _, deletes := h.panel.counts(); deletes != 1 {
		t.Errorf("expected the session to be closed, got %d deletes", deletes)
	}

	if n := len(h.forwarder.connects()); n != 0 {
		t.Errorf("expected no connection attempt, got %d", n)
	}
}

func TestRunProbesClusterAPIAddress(t *testing.T) {
	h := newHarness(t)
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	if strings.Join(h.dialer.addresses, ",") != "cluster.example.com:6443" {
		t.Errorf("expected the probe to dial the cluster API, got %v", h.dialer.addresses)
	}
}

func TestRunMasksPassword(t *testing.T) {
	h := newHarness(t)
	h.start()
	out := h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	port := localPort(t, out)
	if !strings.Contains(out, fmt.Sprintf("mysql://app:****@localhost.kool.cloud:%d/app", port)) {
		t.Errorf("expected the masked URL, got %q", out)
	}

	if strings.Contains(out+h.err.String(), testPassword) {
		t.Errorf("the password must be masked, got %q", out)
	}

	if !strings.Contains(out, "ssl-mode=REQUIRED") || !strings.Contains(out, "--show-password") {
		t.Errorf("expected the TLS hint and the --show-password note, got %q", out)
	}
}

func TestRunShowsPassword(t *testing.T) {
	h := newHarness(t)
	h.options.ShowPassword = true
	h.start()
	out := h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	if !strings.Contains(out, fmt.Sprintf("mysql://app:%s@localhost.kool.cloud:%d/app", testPassword, localPort(t, out))) {
		t.Errorf("expected the URL with the password, got %q", out)
	}
}

func TestRunPostgresAndRedisURLs(t *testing.T) {
	h := newHarness(t)
	h.panel.connection = &api.TunnelConnection{Scheme: "postgres", Username: "app", Password: testPassword, Database: "app"}
	h.panel.target.Engine = "postgres"
	h.start()
	out := h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	if !strings.Contains(out, "postgres://app:****@localhost.kool.cloud:") || !strings.Contains(out, "sslmode=require") {
		t.Errorf("expected the postgres URL and TLS hint, got %q", out)
	}

	if got := connectionURL(&api.TunnelConnection{Scheme: "redis", Password: "p@ss/word"}, Host, 6390, true); got != "redis://:p%40ss%2Fword@localhost.kool.cloud:6390" {
		t.Errorf("unexpected redis URL: %q", got)
	}

	if got := connectionURL(&api.TunnelConnection{Scheme: "redis", Password: "x"}, Host, 6390, false); got != "redis://:****@localhost.kool.cloud:6390" {
		t.Errorf("unexpected masked redis URL: %q", got)
	}
}

func TestRunServiceWithoutConnection(t *testing.T) {
	h := newHarness(t)
	h.panel.connection = nil
	h.panel.target = api.TunnelTarget{Kind: "service", Name: "app", RemotePort: 80}
	h.start()
	out := h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	if !strings.Contains(out, fmt.Sprintf("    localhost.kool.cloud:%d\n", localPort(t, out))) || strings.Contains(out, "TLS") {
		t.Errorf("expected host:port alone, got %q", out)
	}
}

func TestRunFallsBackToLoopback(t *testing.T) {
	for name, resolve := range map[string]Resolver{
		"unresolved": func(context.Context, string) ([]string, error) { return nil, errors.New("no such host") },
		"elsewhere":  func(context.Context, string) ([]string, error) { return []string{"10.1.2.3"}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.options.Resolve = resolve
			h.start()
			out := h.out.waitFor(t, "Ctrl-C closes it.")
			_ = h.stop(t)

			if !strings.Contains(out, fmt.Sprintf("@127.0.0.1:%d/app", localPort(t, out))) {
				t.Errorf("expected 127.0.0.1 in the URL, got %q", out)
			}

			if !strings.Contains(out, "Note: localhost.kool.cloud doesn't resolve to 127.0.0.1") {
				t.Errorf("expected a one-line note, got %q", out)
			}
		})
	}
}

func TestRunJSON(t *testing.T) {
	for _, show := range []bool{false, true} {
		t.Run(fmt.Sprintf("show-password=%v", show), func(t *testing.T) {
			h := newHarness(t)
			h.options.JSON = true
			h.options.ShowPassword = show
			h.start()
			h.err.waitFor(t, "Ctrl-C closes it.")
			_ = h.stop(t)

			out := h.out.String()
			if strings.Count(out, "\n") != 1 || !strings.HasSuffix(out, "}\n") {
				t.Fatalf("expected one JSON object on stdout, got %q", out)
			}

			var info map[string]any
			if err := json.Unmarshal([]byte(out), &info); err != nil {
				t.Fatalf("bad JSON %q: %v", out, err)
			}

			port := int(info["port"].(float64))
			for key, expected := range map[string]any{
				"session_id":    "sess-1",
				"host":          "localhost.kool.cloud",
				"local_address": fmt.Sprintf("127.0.0.1:%d", port),
				"scheme":        "mysql",
				"username":      "app",
				"database":      "app",
				"engine":        "mysql",
				"expires_at":    "2030-01-01T08:00:00Z",
			} {
				if info[key] != expected {
					t.Errorf("expected %s=%v, got %v", key, expected, info[key])
				}
			}

			target, _ := info["target"].(map[string]any)
			if target["kind"] != "database" || target["name"] != "database" || target["remote_port"] != float64(3306) {
				t.Errorf("unexpected target: %v", info["target"])
			}

			password, hasPassword := info["password"]
			url, _ := info["url"].(string)
			if show {
				if password != testPassword || url != fmt.Sprintf("mysql://app:%s@localhost.kool.cloud:%d/app", testPassword, port) {
					t.Errorf("expected the password with --show-password, got %v / %q", password, url)
				}
			} else {
				if hasPassword || strings.Contains(out, testPassword) || url != fmt.Sprintf("mysql://app:****@localhost.kool.cloud:%d/app", port) {
					t.Errorf("expected no password without --show-password, got %q", out)
				}
			}

			if !strings.Contains(h.err.String(), "ssl-mode=REQUIRED") {
				t.Errorf("expected the notes on stderr, got %q", h.err.String())
			}
		})
	}
}

func TestRunTokenNeverInErrors(t *testing.T) {
	h := newHarness(t)
	h.forwarder.connectErr = fmt.Errorf("can't connect to the pod: 401 Unauthorized (Authorization: Bearer %s; token=%s)", testToken, testToken)
	h.start()

	err := h.wait(t)
	if err == nil {
		t.Fatal("expected an error")
	}

	for _, output := range []string{err.Error(), h.err.String(), h.out.String()} {
		if strings.Contains(output, testToken) || strings.Contains(output, "kubeTokenAbc123XyZ") {
			t.Errorf("the cluster token leaked: %q", output)
		}
	}

	if !strings.Contains(err.Error(), "401 Unauthorized") {
		t.Errorf("expected the rest of the error to be kept, got %q", err.Error())
	}

	if _, _, deletes := h.panel.counts(); deletes != 1 {
		t.Errorf("expected the session to be closed, got %d deletes", deletes)
	}
}

func TestRunAPIErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status   int
		body     string
		database bool
		expected []string
	}{
		"exec permission":     {403, `{"message":"This action is unauthorized."}`, false, []string{"This action is unauthorized.", "'exec' permission"}},
		"database permission": {403, `{"message":"This action is unauthorized."}`, true, []string{"'database' permission"}},
		"ports":               {422, `{"message":"The service has several ports.","ports":[80,9000]}`, false, []string{"The service has several ports.", "80, 9000", "--port 80"}},
		"limit":               {429, `{"message":"Your team has 10 open tunnels."}`, false, []string{"Your team has 10 open tunnels.", "Close another tunnel"}},
		"not found":           {404, `{"message":"Environment not found."}`, false, []string{"Environment not found."}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.panel.openStatus, h.panel.openBody = tc.status, tc.body
			if tc.database {
				h.options.Request = api.TunnelOpenRequest{DatabaseID: 7}
			}
			h.start()

			err := h.wait(t)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, expected := range tc.expected {
				if !strings.Contains(err.Error(), expected) {
					t.Errorf("expected %q in %q", expected, err.Error())
				}
			}

			if _, _, deletes := h.panel.counts(); deletes != 0 {
				t.Errorf("no session, no DELETE; got %d", deletes)
			}
		})
	}
}

func TestRunDatabaseAPIErrors(t *testing.T) {
	for name, tc := range map[string]struct {
		status      int
		body        string
		expected    []string
		notExpected []string
	}{
		"permission by name": {403, `{"message":"This action is unauthorized."}`, []string{"'database' permission to open a tunnel to a database"}, nil},
		"permission already said": {403, `{"message":"This API token lacks the 'database' permission.","code":"missing_permission"}`,
			[]string{"lacks the 'database' permission"}, []string{"The API token needs"}},
		"not found hint": {404, `{"message":"Database \"db-orders\" not found in team \"T\".","code":"database_not_found"}`,
			[]string{"not found in team", "kool cloud db list"}, nil},
		"ambiguous hint": {409, `{"message":"The name \"orders\" matches 2 databases.","code":"database_name_ambiguous","ids":[7,9]}`,
			[]string{"matches 2 databases", "Pass the id instead"}, nil},
		"API hint wins": {404, `{"message":"Database not found.","code":"database_not_found","hint":"Ask your team owner."}`,
			nil, []string{"kool cloud db list"}},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.panel.openStatus, h.panel.openBody = tc.status, tc.body
			h.options.Request = api.TunnelOpenRequest{Database: "db-orders"}
			h.start()

			err := h.wait(t)
			if err == nil {
				t.Fatal("expected an error")
			}
			for _, expected := range tc.expected {
				if !strings.Contains(err.Error(), expected) {
					t.Errorf("expected %q in %q", expected, err.Error())
				}
			}
			for _, unexpected := range tc.notExpected {
				if strings.Contains(err.Error(), unexpected) {
					t.Errorf("did not expect %q in %q", unexpected, err.Error())
				}
			}
		})
	}
}

func TestRunLocalPortInUse(t *testing.T) {
	busy, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = busy.Close() }()

	h := newHarness(t)
	h.options.LocalPort = busy.Addr().(*net.TCPAddr).Port
	h.start()

	if err := h.wait(t); err == nil || !strings.Contains(err.Error(), "can't listen on 127.0.0.1") {
		t.Errorf("expected a listen error, got %v", err)
	}

	if opens, _, _ := h.panel.counts(); opens != 0 {
		t.Errorf("no session must be opened when the port is taken, got %d", opens)
	}
}

func TestRunListensOnRequestedLocalPort(t *testing.T) {
	free, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := free.Addr().(*net.TCPAddr).Port
	_ = free.Close()

	h := newHarness(t)
	h.options.LocalPort = port
	h.start()
	out := h.out.waitFor(t, "Ctrl-C closes it.")

	if got := localPort(t, out); got != port {
		t.Errorf("expected local port %d, got %d", port, got)
	}

	_ = h.stop(t)
}

func TestRunSendsRequest(t *testing.T) {
	h := newHarness(t)
	h.options.Request = api.TunnelOpenRequest{Domain: "app.example.com", Service: "app", Port: 8080, Cluster: "c1"}
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")
	_ = h.stop(t)

	body := h.panel.openBodies[0]
	if body["domain"] != "app.example.com" || body["service"] != "app" || body["port"] != float64(8080) || body["cluster"] != "c1" {
		t.Errorf("unexpected open request: %v", body)
	}
}

// fakeClock stands still; its After channels fire when the test says so
type fakeClock struct {
	mu     sync.Mutex
	now    time.Time
	afters []time.Duration
	fire   chan time.Time
}

func newFakeClock(now string) *fakeClock {
	t, _ := time.Parse(time.RFC3339, now)
	return &fakeClock{now: t, fire: make(chan time.Time)}
}

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.afters = append(c.afters, d)
	return c.fire
}

func (c *fakeClock) waits() []time.Duration {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]time.Duration(nil), c.afters...)
}

// assertReleased checks the tunnel let go of its local port and of the
// connection to the pod
func assertReleased(t *testing.T, h *harness, port int) {
	t.Helper()

	listener, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Errorf("expected the local port to be released: %v", err)
	} else {
		_ = listener.Close()
	}

	h.forwarder.mu.Lock()
	defer h.forwarder.mu.Unlock()
	if !h.forwarder.closed {
		t.Error("expected the connection to the pod to be closed")
	}
}

func TestRunEnforcesMaximumDuration(t *testing.T) {
	h := newHarness(t)
	clock := newFakeClock("2030-01-01T00:00:00Z")
	h.options.Clock = clock
	h.start()
	port := localPort(t, h.out.waitFor(t, "Ctrl-C closes it."))

	if waits := clock.waits(); len(waits) != 1 || waits[0] != 8*time.Hour {
		t.Fatalf("expected to wait 8h for the session end, got %v", waits)
	}

	clock.fire <- clock.Now().Add(8 * time.Hour)

	err := h.wait(t)
	expected := "The tunnel reached its maximum duration (8h); run the command again to reopen it."
	if err == nil || err.Error() != expected || !errors.Is(err, ErrSessionExpired) {
		t.Errorf("expected %q, got %v", expected, err)
	}

	if _, _, deletes := h.panel.counts(); deletes != 1 {
		t.Errorf("expected the session to be closed, got %d deletes", deletes)
	}

	assertReleased(t, h, port)
}

func TestRunExpiredSessionEndsRightAway(t *testing.T) {
	h := newHarness(t)
	// the session end already passed: After(0)
	clock := newFakeClock("2030-01-01T09:00:00Z")
	h.options.Clock = clock
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	if waits := clock.waits(); len(waits) != 1 || waits[0] != 0 {
		t.Fatalf("expected no wait, got %v", waits)
	}
	clock.fire <- clock.Now()

	if err := h.wait(t); !errors.Is(err, ErrSessionExpired) {
		t.Errorf("expected the session to expire, got %v", err)
	}
}

func TestRunRearmsMaximumDurationOnRefresh(t *testing.T) {
	h := newHarness(t)
	clock := newFakeClock("2030-01-01T00:00:00Z")
	h.options.Clock = clock
	h.options.PingInterval = 5 * time.Millisecond
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	// keep pinging the session, with a new end
	h.panel.set(func(p *fakePanel) { p.expiresAt = "2030-01-01T04:00:00Z" })
	for deadline := time.Now().Add(5 * time.Second); len(clock.waits()) < 2; {
		if time.Now().After(deadline) {
			t.Fatal("expected the new session end to be taken")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if waits := clock.waits(); waits[1] != 4*time.Hour {
		t.Errorf("expected to wait 4h for the new session end, got %v", waits)
	}

	_ = h.stop(t)
}

func TestRunSessionGoneReleasesEverything(t *testing.T) {
	h := newHarness(t)
	h.options.PingInterval = 10 * time.Millisecond
	h.panel.goneAfter = 1
	h.start()
	port := localPort(t, h.out.waitFor(t, "Ctrl-C closes it."))

	if err := h.wait(t); !errors.Is(err, ErrSessionEnded) {
		t.Fatalf("expected the session to end, got %v", err)
	}

	assertReleased(t, h, port)
}

func TestSafeErrorKeepsClusterIDs(t *testing.T) {
	var (
		sandbox = strings.Repeat("0123456789abcdef", 4)
		hexKey  = strings.Repeat("fedcba9876543210", 4)
		r       = &runner{}
	)
	r.addSecret(testToken)
	r.addSecret(testPassword)

	err := r.safeError(fmt.Errorf("error forwarding port 80 to pod %s, uid : network namespace for sandbox %q is closed; token %s; password=%s; secret=%s",
		sandbox, sandbox, testToken, testPassword, hexKey))
	msg := err.Error()

	if strings.Count(msg, sandbox) != 2 {
		t.Errorf("expected the sandbox ids to be kept: %q", msg)
	}

	for _, secret := range []string{testToken, testPassword, hexKey} {
		if strings.Contains(msg, secret) {
			t.Errorf("a credential leaked (%q): %q", secret, msg)
		}
	}
}

func TestRunRefusesUnsafeClusterAPI(t *testing.T) {
	for name, tc := range map[string]struct {
		server, ca, expected string
	}{
		"http":      {"http://cluster.example.com:6443", testCA, "is not https"},
		"no host":   {"https:///api", testCA, "has no host"},
		"no CA":     {testServer, "", "no valid CA certificate"},
		"CA no PEM": {testServer, "not a certificate", "no valid CA certificate"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.panel.server, h.panel.ca = tc.server, tc.ca
			h.start()

			err := h.wait(t)
			if err == nil || !strings.Contains(err.Error(), tc.expected) || !strings.Contains(err.Error(), "refusing to connect") {
				t.Errorf("expected %q, got %v", tc.expected, err)
			}

			if strings.Contains(err.Error()+h.err.String(), testToken) {
				t.Errorf("the token leaked: %v", err)
			}

			if n := len(h.forwarder.connects()); n != 0 {
				t.Errorf("an unsafe cluster API must never be connected to, got %d", n)
			}

			if len(h.dialer.addresses) != 0 {
				t.Errorf("an unsafe cluster API must not even be probed")
			}

			if _, _, deletes := h.panel.counts(); deletes != 1 {
				t.Errorf("expected the session to be closed, got %d deletes", deletes)
			}
		})
	}
}

func TestRunRefusesUnsafeClusterAPIOnReconnect(t *testing.T) {
	h := newHarness(t)
	h.start()
	port := localPort(t, h.out.waitFor(t, "Ctrl-C closes it."))
	h.forwarder.waitConnect(t)

	h.panel.set(func(p *fakePanel) { p.server = "http://cluster.example.com:6443" })
	h.forwarder.drop()

	if err := h.wait(t); err == nil || !strings.Contains(err.Error(), "is not https") {
		t.Errorf("expected the reconnection to be refused, got %v", err)
	}

	if n := len(h.forwarder.connects()); n != 1 {
		t.Errorf("expected no connection to the unsafe cluster API, got %d connects", n)
	}

	assertReleased(t, h, port)
}

func TestRunEndsOnRefreshRefusal(t *testing.T) {
	for _, status := range []int{401, 403, 404} {
		for _, phase := range []string{"start", "ping", "reconnect"} {
			t.Run(fmt.Sprintf("%d %s", status, phase), func(t *testing.T) {
				h := newHarness(t)
				status := status
				h.panel.refreshAnswer = func(int) (int, string) {
					return status, `{"message":"No such tunnel session."}`
				}

				switch phase {
				case "start":
					h.panel.openReady = false
				case "ping":
					h.options.PingInterval = 5 * time.Millisecond
				}
				h.start()

				if phase == "reconnect" {
					h.out.waitFor(t, "Ctrl-C closes it.")
					h.forwarder.waitConnect(t)
					h.forwarder.drop()
				}

				err := h.wait(t)
				if err == nil || !strings.Contains(err.Error(), "No such tunnel session.") || !errors.Is(err, ErrSessionEnded) {
					t.Errorf("expected the session to end with the API's message, got %v", err)
				}

				h.forwarder.mu.Lock()
				closed := h.forwarder.closed
				h.forwarder.mu.Unlock()
				if !closed {
					t.Error("expected the teardown to close the connection to the pod")
				}
			})
		}
	}
}

func TestRunRetriesTransientRefreshFailures(t *testing.T) {
	h := newHarness(t)
	h.options.PingInterval = 5 * time.Millisecond
	h.panel.refreshAnswer = func(n int) (int, string) {
		switch {
		case n <= 2:
			return 500, `{"message":"Server Error"}`
		case n <= 4:
			return 429, `{"message":"Too Many Attempts."}`
		}
		return 0, ""
	}
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, refreshes, _ := h.panel.counts(); refreshes > 6 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected the tunnel to keep pinging")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if err := h.stop(t); err != nil {
		t.Errorf("transient failures must not end the tunnel, got %v", err)
	}
}

func TestRunDeadlineIsAtMostMaxDuration(t *testing.T) {
	for name, tc := range map[string]struct {
		expiresAt string
		expected  time.Duration
	}{
		"session end":     {"2030-01-01T06:00:00Z", 6 * time.Hour},
		"later than 8h":   {"2030-01-01T10:00:00Z", 8 * time.Hour},
		"missing":         {"", 8 * time.Hour},
		"not a timestamp": {"tomorrow", 8 * time.Hour},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			clock := newFakeClock("2030-01-01T00:00:00Z")
			h.options.Clock = clock
			h.panel.expiresAt = tc.expiresAt
			h.start()
			h.out.waitFor(t, "Ctrl-C closes it.")

			if waits := clock.waits(); len(waits) != 1 || waits[0] != tc.expected {
				t.Errorf("expected to wait %s, got %v", tc.expected, waits)
			}

			clock.fire <- clock.Now()
			err := h.wait(t)
			if !errors.Is(err, ErrSessionExpired) {
				t.Fatalf("expected the tunnel to expire, got %v", err)
			}
			if hours := fmt.Sprintf("(%dh)", int(tc.expected.Hours())); !strings.Contains(err.Error(), hours) {
				t.Errorf("expected %s in %q", hours, err.Error())
			}
		})
	}
}

func TestRunRefreshNeverPushesDeadlineLater(t *testing.T) {
	h := newHarness(t)
	clock := newFakeClock("2030-01-01T00:00:00Z")
	h.options.Clock = clock
	h.options.PingInterval = 5 * time.Millisecond
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	h.panel.set(func(p *fakePanel) { p.expiresAt = "2030-01-02T00:00:00Z" })
	_, before, _ := h.panel.counts()
	for deadline := time.Now().Add(5 * time.Second); ; {
		if _, refreshes, _ := h.panel.counts(); refreshes > before+3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("expected the session to be pinged")
		}
		time.Sleep(5 * time.Millisecond)
	}

	if waits := clock.waits(); len(waits) != 1 || waits[0] != 8*time.Hour {
		t.Errorf("a later session end must not move the deadline, got %v", waits)
	}

	_ = h.stop(t)
}

func TestRunSkipsProbeThroughProxy(t *testing.T) {
	h := newHarness(t)
	h.options.Dialer = failDialer{}
	h.options.Verbose = true
	h.options.Proxy = func(r *http.Request) (*url.URL, error) {
		if r.URL.Host != "cluster.example.com:6443" {
			t.Errorf("unexpected proxy lookup for %v", r.URL)
		}
		return url.Parse("http://proxy.example.com:3128")
	}
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")

	if !strings.Contains(h.err.String(), "skipping the direct reachability probe") {
		t.Errorf("expected a verbose note, got %q", h.err.String())
	}

	if err := h.stop(t); err != nil {
		t.Errorf("unexpected error: %v", err)
	}
}

func TestRunProbesWithoutProxy(t *testing.T) {
	h := newHarness(t)
	h.options.Dialer = failDialer{}
	h.options.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	h.start()

	if err := h.wait(t); err == nil || !strings.Contains(err.Error(), "Can't reach the cluster API") {
		t.Errorf("expected the probe to run, got %v", err)
	}
}

func TestPingIntervalIsBounded(t *testing.T) {
	for seconds, expected := range map[int]time.Duration{
		0:    30 * time.Second,
		1:    5 * time.Second,
		30:   30 * time.Second,
		600:  60 * time.Second,
		3600: 60 * time.Second,
	} {
		r := &runner{session: &api.TunnelSession{PingInterval: seconds}}
		if got := r.pingInterval(); got != expected {
			t.Errorf("ping_interval %d: expected %s, got %s", seconds, expected, got)
		}
	}
}

func TestHostForRequiresOnlyLoopback(t *testing.T) {
	for name, tc := range map[string]struct {
		addresses []string
		expected  string
	}{
		"loopback":       {[]string{"127.0.0.1"}, Host},
		"loopback twice": {[]string{"127.0.0.1", "127.0.0.1"}, Host},
		"with ::1":       {[]string{"127.0.0.1", "::1"}, loopback},
		"only ::1":       {[]string{"::1"}, loopback},
		"with public":    {[]string{"127.0.0.1", "203.0.113.7"}, loopback},
		"other loopback": {[]string{"127.0.0.2"}, loopback},
		"none":           {nil, loopback},
	} {
		t.Run(name, func(t *testing.T) {
			host, _ := hostFor(context.Background(), func(context.Context, string) ([]string, error) {
				return tc.addresses, nil
			})
			if host != tc.expected {
				t.Errorf("expected %s, got %s", tc.expected, host)
			}
		})
	}
}

func TestRunCtrlCWhileOpeningClosesTheSession(t *testing.T) {
	h := newHarness(t)
	h.panel.openGate = make(chan struct{})
	h.start()
	h.err.waitFor(t, "Opening a tunnel")

	// Ctrl-C while the open request is on its way, which then answers
	h.cancel()
	time.Sleep(20 * time.Millisecond)
	close(h.panel.openGate)

	if err := h.wait(t); err != nil {
		t.Errorf("expected no error on Ctrl-C, got %v", err)
	}

	if opens, _, deletes := h.panel.counts(); opens != 1 || deletes != 1 {
		t.Errorf("expected the session opened meanwhile to be closed, got %d opens, %d deletes", opens, deletes)
	}
}

func TestRunArmsEarlierDeadlineLearnedOnReconnect(t *testing.T) {
	h := newHarness(t)
	clock := newFakeClock("2030-01-01T00:00:00Z")
	h.options.Clock = clock
	h.start()
	h.out.waitFor(t, "Ctrl-C closes it.")
	h.forwarder.waitConnect(t)

	// the reconnection's refresh brings the session end closer
	h.panel.set(func(p *fakePanel) { p.expiresAt = "2030-01-01T03:00:00Z" })
	h.forwarder.drop()
	h.forwarder.waitConnect(t)

	for deadline := time.Now().Add(5 * time.Second); len(clock.waits()) < 2; {
		if time.Now().After(deadline) {
			t.Fatalf("expected the earlier deadline to be armed, got %v", clock.waits())
		}
		time.Sleep(5 * time.Millisecond)
	}

	if waits := clock.waits(); waits[1] != 3*time.Hour {
		t.Fatalf("expected to wait 3h for the earlier end, got %v", waits)
	}

	clock.fire <- clock.Now().Add(3 * time.Hour)

	err := h.wait(t)
	if !errors.Is(err, ErrSessionExpired) || !strings.Contains(err.Error(), "(3h)") {
		t.Errorf("expected the tunnel to expire at the earlier end, got %v", err)
	}
}

func TestRunSingleNotFoundIsRetried(t *testing.T) {
	t.Run("start", func(t *testing.T) {
		h := newHarness(t)
		h.panel.openReady = false
		h.panel.refreshAnswer = func(n int) (int, string) {
			if n == 1 {
				return 404, `{"message":"Not found."}`
			}
			return 0, ""
		}
		h.start()
		h.out.waitFor(t, "Ctrl-C closes it.")

		if err := h.stop(t); err != nil {
			t.Errorf("a single 404 must not end the session, got %v", err)
		}
	})

	t.Run("ping", func(t *testing.T) {
		h := newHarness(t)
		h.options.PingInterval = 5 * time.Millisecond
		// every other ping is a 404: never two in a row
		h.panel.refreshAnswer = func(n int) (int, string) {
			if n%2 == 1 {
				return 404, `{"message":"Not found."}`
			}
			return 0, ""
		}
		h.start()
		h.out.waitFor(t, "Ctrl-C closes it.")

		for deadline := time.Now().Add(5 * time.Second); ; {
			if _, refreshes, _ := h.panel.counts(); refreshes > 8 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("expected the tunnel to keep pinging")
			}
			time.Sleep(5 * time.Millisecond)
		}

		if err := h.stop(t); err != nil {
			t.Errorf("404s that are not in a row must not end the session, got %v", err)
		}
	})

	t.Run("two in a row", func(t *testing.T) {
		h := newHarness(t)
		h.options.PingInterval = 5 * time.Millisecond
		h.panel.refreshAnswer = func(n int) (int, string) {
			if n >= 3 {
				return 404, `{"message":"Not found."}`
			}
			return 0, ""
		}
		h.start()

		err := h.wait(t)
		if !errors.Is(err, ErrSessionEnded) || !strings.Contains(err.Error(), "Not found.") {
			t.Errorf("expected two 404s in a row to end the session, got %v", err)
		}

		if _, refreshes, _ := h.panel.counts(); refreshes != 4 {
			t.Errorf("expected the session to end at the second 404 in a row (refresh 4), got %d refreshes", refreshes)
		}
	})
}

func TestRunAnimatedWaitEndsBeforeTheConnectionDetails(t *testing.T) {
	h := newHarness(t)
	h.panel.openReady = false
	h.panel.startingRefreshes = 2
	h.options.Animate = true
	// one stream, as a terminal shows stdout and stderr
	h.out = h.err
	h.start()

	screen := h.err.waitFor(t, "Ctrl-C closes it.")

	ready := strings.Index(screen, "Tunnel to ")
	if ready < 0 {
		t.Fatalf("no connection details in %q", screen)
	}
	waiting, details := screen[:ready], screen[ready:]

	for _, text := range []string{`Opening a tunnel to service "database" of app.example.com`, "Waiting for the target to be ready"} {
		if !strings.Contains(waiting, text) {
			t.Errorf("expected the spinner to say %q, got %q", text, waiting)
		}
	}
	if strings.Contains(waiting, "...\n") {
		t.Errorf("the waits are the spinner's, not lines of their own: %q", waiting)
	}
	if !strings.HasSuffix(waiting, "\r\x1b[K") {
		t.Errorf("the spinner line must be cleared before the details, got %q", waiting)
	}
	if strings.ContainsAny(details, "\r\x1b") {
		t.Errorf("the spinner must not draw over the details: %q", details)
	}

	if err := h.stop(t); err != nil {
		t.Errorf("Ctrl-C must end without error, got %v", err)
	}
	if after := h.err.String()[len(screen):]; strings.ContainsAny(after, "\r\x1b") || !strings.Contains(after, "Closing the tunnel...") {
		t.Errorf("expected plain lines after the tunnel opened, got %q", after)
	}
}

func TestRunAnimatedWaitEndsOnFailure(t *testing.T) {
	// whatever the developer's environment: the line is checked uncolored
	t.Setenv("NO_COLOR", "1")

	h := newHarness(t)
	h.options.Animate = true
	h.options.Dialer = failDialer{}
	// no proxy from the environment: through one, the probe is skipped
	h.options.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	h.start()

	if err := h.wait(t); err == nil {
		t.Fatal("expected the unreachable cluster API error")
	}

	// the spinner line is cleared, then one line tells what failed, with
	// how long it took when that was two seconds or more
	failed := regexp.MustCompile(`\r\x1b\[K` + regexp.QuoteMeta(ui.DefaultSymbols().Failure+` Could not open a tunnel to service "database" of app.example.com`) + `( \([0-9.hms]+\))?\n$`)
	if errOut := h.err.String(); !failed.MatchString(errOut) {
		t.Errorf("the spinner must give way to one line telling what failed, before the error is printed; got %q", errOut)
	}
}

func TestRunAnimatedWaitFailureColorsTheSymbolOnly(t *testing.T) {
	t.Setenv("CLICOLOR_FORCE", "1")
	t.Setenv("NO_COLOR", "")
	if err := os.Unsetenv("NO_COLOR"); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t)
	h.options.Animate = true
	h.options.Dialer = failDialer{}
	// no proxy from the environment: through one, the probe is skipped
	h.options.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	h.start()

	if err := h.wait(t); err == nil {
		t.Fatal("expected the unreachable cluster API error")
	}

	if errOut := h.err.String(); !strings.Contains(errOut, "\r\x1b[K\x1b[31m"+ui.DefaultSymbols().Failure+"\x1b[0m Could not open a tunnel to") {
		t.Errorf("expected the red symbol on the failure line, got %q", errOut)
	}
}

func TestRunAnimatedWaitCtrlCLeavesNoLine(t *testing.T) {
	h := newHarness(t)
	h.panel.openReady = false
	h.panel.startingRefreshes = 1 << 30
	h.options.Animate = true
	h.start()

	h.err.waitFor(t, "Waiting for the target to be ready")
	if err := h.stop(t); err != nil {
		t.Fatalf("Ctrl-C must end without error, got %v", err)
	}

	if errOut := h.err.String(); !strings.HasSuffix(errOut, "\r\x1b[K") || strings.Contains(errOut, "Could not open") {
		t.Errorf("a Ctrl-C while opening is no failure: the spinner just goes; got %q", errOut)
	}
}

func TestRunWithoutAnimationPrintsTheWaits(t *testing.T) {
	h := newHarness(t)
	h.panel.openReady = false
	h.panel.startingRefreshes = 1
	h.start()

	h.out.waitFor(t, "Ctrl-C closes it.")
	if errOut := h.err.String(); !strings.HasPrefix(errOut, "Opening a tunnel to service \"database\" of app.example.com...\nWaiting for the target to be ready...\n") || strings.ContainsAny(errOut, "\r\x1b") {
		t.Errorf("expected the waits as plain lines, got %q", errOut)
	}

	if err := h.stop(t); err != nil {
		t.Errorf("Ctrl-C must end without error, got %v", err)
	}
}
