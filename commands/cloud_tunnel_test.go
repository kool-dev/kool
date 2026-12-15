package commands

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"errors"
	"kool-dev/kool/core/environment"
	"kool-dev/kool/services/cloud/api"
	"kool-dev/kool/services/cloud/tunnel"
	"math/big"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"
)

// tunnelTestCA is a valid CA certificate, as the tunnel requires one
var tunnelTestCA = func() string {
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "test-ca"},
		NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour),
		IsCA: true, BasicConstraintsValid: true, KeyUsage: x509.KeyUsageCertSign,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		panic(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}()

// fakeTunnelAPI is an in-memory tunnel sessions API
type fakeTunnelAPI struct {
	mu      sync.Mutex
	opened  []api.TunnelOpenRequest
	deletes int
	openErr error
}

func (f *fakeTunnelAPI) session() *api.TunnelSession {
	return &api.TunnelSession{
		ID: "sess-1", Status: api.TunnelStatusReady, ExpiresAt: "2030-01-01T08:00:00Z", PingInterval: 30,
		Target:     api.TunnelTarget{Kind: "database", Name: "database", Engine: "mysql", RemotePort: 3306},
		Connection: &api.TunnelConnection{Scheme: "mysql", Username: "app", Password: "pw-123", Database: "app"},
		Kube:       &api.TunnelKube{Server: "https://cluster.example.com:6443", CA: tunnelTestCA, Token: "kube-token", Namespace: "ns", Pod: "pod", Port: 3306},
	}
}

func (f *fakeTunnelAPI) Open(_ context.Context, req api.TunnelOpenRequest) (*api.TunnelSession, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.opened = append(f.opened, req)
	if f.openErr != nil {
		return nil, f.openErr
	}
	return f.session(), nil
}

func (f *fakeTunnelAPI) Refresh(context.Context, string) (*api.TunnelSession, error) {
	return f.session(), nil
}

func (f *fakeTunnelAPI) Close(context.Context, string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.deletes++
	return nil
}

type nopForwarder struct{}

func (nopForwarder) Connect(context.Context, tunnel.Target) (<-chan struct{}, error) {
	return make(chan struct{}), nil
}
func (nopForwarder) Forward(net.Conn) error { return nil }
func (nopForwarder) Close() error           { return nil }

type pipeDialer struct{}

func (pipeDialer) DialContext(context.Context, string, string) (net.Conn, error) {
	client, server := net.Pipe()
	_ = server.Close()
	return client, nil
}

// lockedBuffer is safe to read while the command writes to it
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newTestTunnelCommand wires kool cloud tunnel with fakes under a fake root;
// the tunnel is "Ctrl-C'ed" as soon as it prints "Ctrl-C closes it."
func newTestTunnelCommand(t *testing.T, args ...string) (root *cobra.Command, fakeAPI *fakeTunnelAPI, out, errOut *lockedBuffer) {
	t.Helper()

	cloud := NewCloud()
	cloud.env = environment.NewFakeEnvStorage()
	cloud.env.Set("KOOL_API_TOKEN", "api-token")

	fakeAPI = &fakeTunnelAPI{}
	out, errOut = &lockedBuffer{}, &lockedBuffer{}

	tunnelService := NewKoolCloudTunnel()
	tunnelService.env = cloud.env
	tunnelService.api = fakeAPI
	tunnelService.newForwarder = func() tunnel.Forwarder { return nopForwarder{} }
	tunnelService.dialer = pipeDialer{}
	tunnelService.resolve = func(context.Context, string) ([]string, error) { return []string{"127.0.0.1"}, nil }
	tunnelService.signalContext = func(parent context.Context) (context.Context, context.CancelFunc) {
		ctx, cancel := context.WithCancel(parent)
		go func() {
			for ctx.Err() == nil {
				if strings.Contains(out.String()+errOut.String(), "Ctrl-C closes it.") {
					cancel()
					return
				}
				time.Sleep(5 * time.Millisecond)
			}
		}()
		return ctx, cancel
	}

	cloudCmd := NewCloudCommand(cloud)
	cloudCmd.AddCommand(NewCloudTunnelCommand(tunnelService))

	root = &cobra.Command{Use: "kool", PersistentPreRunE: func(*cobra.Command, []string) error { return nil }}
	root.AddCommand(cloudCmd)
	root.SetOut(out)
	root.SetErr(errOut)
	root.SetArgs(append([]string{"cloud", "tunnel"}, args...))
	root.SilenceUsage = true
	root.SilenceErrors = true

	return
}

func TestCloudTunnelArgs(t *testing.T) {
	for name, tc := range map[string]struct {
		args     []string
		expected string
	}{
		"nothing":                {[]string{"--domain", "app.example.com"}, "missing the SERVICE"},
		"both":                   {[]string{"database", "--database", "4", "--domain", "app.example.com"}, "either a SERVICE or --database"},
		"two services":           {[]string{"app", "worker", "--domain", "app.example.com"}, "expected one SERVICE"},
		"service without domain": {[]string{"database"}, "missing deploy domain"},
		"bad database id":        {[]string{"--database", "0"}, "--database takes the id or the name"},
		"bad database name":      {[]string{"--database", "db/orders"}, "--database takes the id or the name"},
		"database with spaces":   {[]string{"--database", "my db"}, "--database takes the id or the name"},
		"port with database":     {[]string{"--database", "4", "--port", "5432"}, "--port is for a SERVICE tunnel"},
		"bad port":               {[]string{"app", "--port", "70000", "--domain", "app.example.com"}, "not a valid port"},
		"bad local port":         {[]string{"app", "--local-port", "-1", "--domain", "app.example.com"}, "not a valid port"},
	} {
		t.Run(name, func(t *testing.T) {
			root, fakeAPI, _, _ := newTestTunnelCommand(t, tc.args...)

			err := root.Execute()
			if err == nil || !strings.Contains(err.Error(), tc.expected) {
				t.Errorf("expected an error with %q, got %v", tc.expected, err)
			}

			if len(fakeAPI.opened) != 0 {
				t.Errorf("no tunnel must be opened on bad arguments")
			}
		})
	}
}

func TestCloudTunnelDatabaseByName(t *testing.T) {
	for name, tc := range map[string]struct {
		ref      string
		expected api.TunnelOpenRequest
	}{
		"release name":       {"db-orders", api.TunnelOpenRequest{Database: "db-orders"}},
		"create name":        {"orders", api.TunnelOpenRequest{Database: "orders"}},
		"shared name":        {"e12_mysql", api.TunnelOpenRequest{Database: "e12_mysql"}},
		"numeric id":         {"4242", api.TunnelOpenRequest{DatabaseID: 4242}},
		"name with a number": {"12orders", api.TunnelOpenRequest{Database: "12orders"}},
	} {
		t.Run(name, func(t *testing.T) {
			root, fakeAPI, _, _ := newTestTunnelCommand(t, "--database", tc.ref)

			if err := root.Execute(); err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if len(fakeAPI.opened) != 1 || fakeAPI.opened[0] != tc.expected {
				t.Errorf("expected %+v, got %+v", tc.expected, fakeAPI.opened)
			}
		})
	}
}

func TestCloudTunnelDatabaseNeedsNoDomain(t *testing.T) {
	root, fakeAPI, out, _ := newTestTunnelCommand(t, "--database", "42")

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fakeAPI.opened) != 1 || fakeAPI.opened[0] != (api.TunnelOpenRequest{DatabaseID: 42}) {
		t.Errorf("unexpected open requests: %+v", fakeAPI.opened)
	}

	if fakeAPI.deletes != 1 {
		t.Errorf("expected the session to be closed on Ctrl-C, got %d deletes", fakeAPI.deletes)
	}

	if !strings.Contains(out.String(), "mysql://app:****@localhost.kool.cloud:") {
		t.Errorf("expected the masked URL, got %q", out.String())
	}
}

func TestCloudTunnelService(t *testing.T) {
	root, fakeAPI, _, _ := newTestTunnelCommand(t, "app", "--port", "8080", "--domain", "app.example.com")

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(fakeAPI.opened) != 1 || fakeAPI.opened[0] != (api.TunnelOpenRequest{Domain: "app.example.com", Service: "app", Port: 8080}) {
		t.Errorf("unexpected open requests: %+v", fakeAPI.opened)
	}
}

func TestCloudTunnelJSON(t *testing.T) {
	root, _, out, errOut := newTestTunnelCommand(t, "--database", "42", "--json")

	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	var info map[string]any
	if err := json.Unmarshal([]byte(out.String()), &info); err != nil || strings.Count(out.String(), "\n") != 1 {
		t.Fatalf("expected one JSON object on stdout, got %q (%v)", out.String(), err)
	}

	if _, hasPassword := info["password"]; hasPassword || strings.Contains(out.String(), "pw-123") {
		t.Errorf("no password without --show-password: %q", out.String())
	}

	if !strings.Contains(errOut.String(), "Ctrl-C closes it.") {
		t.Errorf("expected the human notes on stderr, got %q", errOut.String())
	}

	root, _, out, _ = newTestTunnelCommand(t, "--database", "42", "--json", "--show-password")
	if err := root.Execute(); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if !strings.Contains(out.String(), `"password":"pw-123"`) {
		t.Errorf("expected the password with --show-password: %q", out.String())
	}
}

func TestCloudTunnelAPIError(t *testing.T) {
	root, fakeAPI, _, _ := newTestTunnelCommand(t, "--database", "42")
	fakeAPI.openErr = &api.ErrAPI{Status: 403, Message: "This action is unauthorized."}

	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "'database' permission") {
		t.Errorf("expected the permission hint, got %v", err)
	}

	var apiErr *api.ErrAPI
	if !errors.As(err, &apiErr) {
		t.Errorf("expected the API error to be kept in the chain")
	}
}
