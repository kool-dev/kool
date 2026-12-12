package tunnel

import (
	"bufio"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"go/parser"
	"go/token"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	streamhttp "k8s.io/streaming/pkg/httpstream"
	streamspdy "k8s.io/streaming/pkg/httpstream/spdy"
)

// testCA is a valid CA certificate no test server is signed by
var testCA = generateCA()

// generateCA creates a self-signed CA certificate, in PEM
func generateCA() string {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		panic(err)
	}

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
}

// fakeKubeAPI is a cluster API serving port-forward for one pod: it echoes
// what each data stream gets, prefixed with the port it was asked for
type fakeKubeAPI struct {
	server *httptest.Server
	ca     string
	token  string

	mu    sync.Mutex
	conns []streamhttp.Connection
	auths []string
}

func newFakeKubeAPI(t *testing.T, token string) *fakeKubeAPI {
	t.Helper()

	k := &fakeKubeAPI{token: token}
	k.server = httptest.NewTLSServer(http.HandlerFunc(k.serve))
	t.Cleanup(k.server.Close)

	k.ca = string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.server.Certificate().Raw}))

	return k
}

func (k *fakeKubeAPI) serve(w http.ResponseWriter, r *http.Request) {
	k.mu.Lock()
	k.auths = append(k.auths, r.Header.Get("Authorization"))
	k.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+k.token {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"kind":"Status","message":"Unauthorized"}`)
		return
	}

	if r.Method != http.MethodPost || r.URL.Path != "/api/v1/namespaces/ns/pods/pod-1/portforward" {
		w.WriteHeader(http.StatusNotFound)
		_, _ = io.WriteString(w, `{"kind":"Status","message":"pods \"x\" not found"}`)
		return
	}

	if _, err := streamhttp.Handshake(r, w, []string{portForwardProtocol}); err != nil {
		return
	}

	var (
		mu           sync.Mutex
		errorStreams = map[string]streamhttp.Stream{}
	)

	conn := streamspdy.NewResponseUpgrader().UpgradeResponse(w, r, func(stream streamhttp.Stream, replySent <-chan struct{}) error {
		headers := stream.Headers()
		id := headers.Get(headerRequestID)

		switch headers.Get(headerStreamType) {
		case streamTypeError:
			mu.Lock()
			errorStreams[id] = stream
			mu.Unlock()
		case streamTypeData:
			go func() {
				<-replySent
				reader := bufio.NewReader(stream)
				for {
					line, err := reader.ReadString('\n')
					if line != "" {
						_, _ = io.WriteString(stream, "port "+headers.Get(headerPort)+": "+line)
					}
					if err != nil {
						break
					}
				}
				_ = stream.Close()

				mu.Lock()
				if errorStream := errorStreams[id]; errorStream != nil {
					_ = errorStream.Close()
				}
				mu.Unlock()
			}()
		}

		return nil
	})
	if conn == nil {
		return
	}

	k.mu.Lock()
	k.conns = append(k.conns, conn)
	k.mu.Unlock()

	<-conn.CloseChan()
}

// dropAll closes every port-forward connection, as when the pod goes away
func (k *fakeKubeAPI) dropAll() {
	k.mu.Lock()
	defer k.mu.Unlock()
	for _, conn := range k.conns {
		_ = conn.Close()
	}
}

func (k *fakeKubeAPI) target(token string) Target {
	return Target{Server: k.server.URL, CA: k.ca, Token: token, Namespace: "ns", Pod: "pod-1", Port: 3306}
}

// forwardLine forwards one local connection carrying line, returning the answer
func forwardLine(t *testing.T, f Forwarder, line string) (string, error) {
	t.Helper()

	local, remote := net.Pipe()
	done := make(chan error, 1)
	go func() {
		done <- f.Forward(local)
		_ = local.Close()
	}()

	_ = remote.SetDeadline(time.Now().Add(5 * time.Second))
	if _, err := io.WriteString(remote, line+"\n"); err != nil {
		_ = remote.Close()
		return "", <-done
	}

	answer, _ := bufio.NewReader(remote).ReadString('\n')
	_ = remote.Close()

	return strings.TrimSpace(answer), <-done
}

func TestKubeForwarderForwards(t *testing.T) {
	k := newFakeKubeAPI(t, testToken)
	f := NewKubeForwarder()
	defer func() { _ = f.Close() }()

	lost, err := f.Connect(context.Background(), k.target(testToken))
	if err != nil {
		t.Fatalf("unexpected connect error: %v", err)
	}

	for i := 0; i < 3; i++ {
		answer, err := forwardLine(t, f, "hello "+strconv.Itoa(i))
		if err != nil {
			t.Fatalf("unexpected forward error: %v", err)
		}
		if answer != "port 3306: hello "+strconv.Itoa(i) {
			t.Errorf("unexpected answer: %q", answer)
		}
	}

	if k.auths[0] != "Bearer "+testToken {
		t.Errorf("expected the session token as bearer, got %q", k.auths[0])
	}

	select {
	case <-lost:
		t.Error("the connection must not be lost")
	default:
	}

	// the pod goes away
	k.dropAll()
	select {
	case <-lost:
	case <-time.After(5 * time.Second):
		t.Fatal("expected the lost connection to be noticed")
	}

	if _, err := forwardLine(t, f, "again"); err == nil {
		t.Error("expected forwarding over a lost connection to fail")
	}
}

func TestKubeForwarderRejectedToken(t *testing.T) {
	k := newFakeKubeAPI(t, testToken)
	f := NewKubeForwarder()

	_, err := f.Connect(context.Background(), k.target(testToken2))
	if err == nil {
		t.Fatal("expected a rejected token to fail")
	}

	if strings.Contains(err.Error(), testToken2) || strings.Contains(err.Error(), testToken) {
		t.Errorf("the token leaked into the error: %v", err)
	}

	if err := f.Forward(nil); err != ErrNotConnected {
		t.Errorf("expected ErrNotConnected without a connection, got %v", err)
	}
}

func TestKubeForwarderUntrustedServer(t *testing.T) {
	k := newFakeKubeAPI(t, testToken)

	// a CA of its own (all httptest servers share one certificate)
	target := k.target(testToken)
	target.CA = generateCA()

	if _, err := NewKubeForwarder().Connect(context.Background(), target); err == nil {
		t.Fatal("expected a server not signed by the given CA to be refused")
	}

	if len(k.auths) != 0 {
		t.Error("the token must not be sent to a server that failed TLS verification")
	}
}

// TestRestConfigIgnoresKubeconfig proves the client configuration comes from
// the session alone: a kubeconfig in the environment or the home folder is
// never read
func TestRestConfigIgnoresKubeconfig(t *testing.T) {
	home := t.TempDir()
	kubeconfig := filepath.Join(home, ".kube", "config")
	_ = os.MkdirAll(filepath.Dir(kubeconfig), 0o700)
	_ = os.WriteFile(kubeconfig, []byte("apiVersion: v1\nclusters:\n- cluster:\n    server: https://must-not-be-used.invalid\n  name: x\n"), 0o600)
	t.Setenv("HOME", home)
	t.Setenv("KUBECONFIG", kubeconfig)

	target := Target{Server: "https://cluster.example.com:6443", CA: "ca", Token: "tok"}
	cfg := restConfig(target)

	if cfg.Host != target.Server || cfg.BearerToken != "tok" || string(cfg.CAData) != "ca" ||
		cfg.BearerTokenFile != "" || cfg.CAFile != "" || cfg.ExecProvider != nil || cfg.AuthProvider != nil {
		t.Errorf("unexpected config: %+v", cfg)
	}

	files, _ := filepath.Glob("*.go")
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}

		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatal(err)
		}

		for _, spec := range parsed.Imports {
			if path := strings.Trim(spec.Path.Value, `"`); strings.Contains(path, "clientcmd") {
				t.Errorf("%s imports %s: the tunnel must never load a kubeconfig", file, path)
			}
		}

		source, _ := os.ReadFile(file)
		for _, banned := range []string{"InClusterConfig", `"KUBECONFIG"`, "RecommendedHomeFile", "BuildConfigFromFlags"} {
			if strings.Contains(string(source), banned) {
				t.Errorf("%s uses %s: the tunnel must never load a kubeconfig", file, banned)
			}
		}
	}
}

func TestPortForwardURL(t *testing.T) {
	u, err := portForwardURL(Target{Server: "https://cluster.example.com:6443/prefix/", Namespace: "ns", Pod: "pod-1"})
	if err != nil || u.String() != "https://cluster.example.com:6443/prefix/api/v1/namespaces/ns/pods/pod-1/portforward" {
		t.Errorf("unexpected URL %v (%v)", u, err)
	}

	if _, err := portForwardURL(Target{Server: "not a url"}); err == nil {
		t.Error("expected a bad server to fail")
	}
}

func TestKubeForwarderNeverFollowsRedirects(t *testing.T) {
	var (
		mu       sync.Mutex
		received []string
	)
	elsewhere := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		received = append(received, r.Header.Get("Authorization"))
		mu.Unlock()
		w.WriteHeader(http.StatusNotFound)
	}))
	defer elsewhere.Close()

	redirecting := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}))
	defer redirecting.Close()

	ca := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: redirecting.Certificate().Raw}))
	target := Target{Server: redirecting.URL, CA: ca, Token: testToken, Namespace: "ns", Pod: "pod-1", Port: 3306}

	if _, err := NewKubeForwarder().Connect(context.Background(), target); err == nil {
		t.Error("expected a redirect to fail the connection")
	}

	mu.Lock()
	defer mu.Unlock()
	if len(received) != 0 {
		t.Errorf("the redirect was followed, sending %d requests elsewhere", len(received))
	}
}

func TestKubeForwarderRefusesUnsafeTargets(t *testing.T) {
	k := newFakeKubeAPI(t, testToken)

	plain := k.target(testToken)
	plain.Server = strings.Replace(plain.Server, "https://", "http://", 1)

	noCA := k.target(testToken)
	noCA.CA = ""

	for name, target := range map[string]Target{"http": plain, "no CA": noCA} {
		if _, err := NewKubeForwarder().Connect(context.Background(), target); err == nil || !strings.Contains(err.Error(), "refusing to connect") {
			t.Errorf("%s: expected the target to be refused, got %v", name, err)
		}
	}

	k.mu.Lock()
	defer k.mu.Unlock()
	if len(k.auths) != 0 {
		t.Errorf("an unsafe target must get no request, got %d", len(k.auths))
	}
}
