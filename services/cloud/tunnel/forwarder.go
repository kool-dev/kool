// Package tunnel connects a local port to a port of a pod in a Kool.dev
// Cloud cluster, through the cluster API, as kubectl port-forward does.
//
// It never reads a kubeconfig (no ~/.kube/config, no KUBECONFIG, no
// in-cluster config): the client configuration is built in memory, only
// from the server, CA and token the Kool.dev Cloud API hands out for the
// tunnel session, and the token is never written to disk or passed on a
// command line.
package tunnel

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-logr/logr"
	utilruntime "k8s.io/apimachinery/pkg/util/runtime"
	"k8s.io/client-go/rest"
	"k8s.io/client-go/transport/spdy"
	"k8s.io/klog/v2"
	"k8s.io/streaming/pkg/httpstream"
)

// portForwardProtocol is the port-forward streaming protocol of the
// cluster API (the same value as client-go's
// portforward.PortForwardProtocolV1Name; that package is not imported,
// as it brings the whole core API types along)
const portForwardProtocol = "portforward.k8s.io"

// stream headers of the port-forward protocol (as in k8s.io/api/core/v1)
const (
	headerStreamType = "streamType"
	headerPort       = "port"
	headerRequestID  = "requestID"

	streamTypeError = "error"
	streamTypeData  = "data"
)

// dialTimeout bounds how long opening the connection to the cluster API takes
const dialTimeout = 20 * time.Second

// ErrNotConnected tells a local connection could not be forwarded as there
// is no working connection to the pod; nothing was sent, so it can be
// retried once reconnected
var ErrNotConnected = errors.New("not connected to the pod")

// Target is where a tunnel connects to: a port of a pod, reached through
// the cluster API at Server, trusting CA, authenticated by Token
type Target struct {
	Server    string
	CA        string
	Token     string
	Namespace string
	Pod       string
	Port      int
}

// samePod tells whether both targets reach the same port of the same pod,
// whatever their credentials
func (t Target) samePod(other Target) bool {
	return t.Server == other.Server && t.Namespace == other.Namespace && t.Pod == other.Pod && t.Port == other.Port
}

// Forwarder carries local connections to a pod port
type Forwarder interface {
	// Connect opens the connection to the target pod, replacing any
	// previous one; the returned channel is closed once it is lost
	Connect(ctx context.Context, target Target) (lost <-chan struct{}, err error)

	// Forward carries one local connection to the pod port until either
	// side closes it. It fails with ErrNotConnected when the connection
	// to the pod is missing or broken before anything was sent.
	Forward(conn net.Conn) error

	// Close closes the connection to the pod
	Close() error
}

var silenceOnce sync.Once

// silenceClientGo keeps client-go from logging to stderr: its errors are
// handled, and shown, by the tunnel itself
func silenceClientGo() {
	silenceOnce.Do(func() {
		klog.LogToStderr(false)
		klog.SetOutput(io.Discard)
		klog.SetLogger(logr.Discard())
		utilruntime.ErrorHandlers = []utilruntime.ErrorHandler{
			func(context.Context, error, string, ...interface{}) {},
		}
	})
}

// kubeForwarder is the Forwarder over the cluster API port-forward
// endpoint (SPDY), owning no listener: each local connection gets its own
// pair of streams on one shared connection to the pod
type kubeForwarder struct {
	mu        sync.Mutex
	conn      httpstream.Connection
	port      int
	requestID int
}

// NewKubeForwarder creates the Forwarder over the cluster API
func NewKubeForwarder() Forwarder {
	silenceClientGo()

	return &kubeForwarder{}
}

// badTargetError is a cluster API address or CA the tunnel refuses: the
// token is only ever sent over TLS verified against the session's CA
type badTargetError struct {
	reason string
}

func (e *badTargetError) Error() string {
	return "refusing to connect to the cluster API: " + e.reason
}

// validateTarget checks the target is reached over https, at a host, and
// verified against a CA holding at least one certificate - so the token is
// never sent in clear text, nor to a server the system trust store vouches
// for instead
func validateTarget(target Target) error {
	u, err := url.Parse(target.Server)
	if err != nil {
		return &badTargetError{reason: "its address can't be parsed"}
	}

	if u.Scheme != "https" {
		return &badTargetError{reason: fmt.Sprintf("its address %s is not https", u.Redacted())}
	}

	if u.Hostname() == "" {
		return &badTargetError{reason: "its address has no host"}
	}

	if !x509.NewCertPool().AppendCertsFromPEM([]byte(target.CA)) {
		return &badTargetError{reason: "the session has no valid CA certificate for it"}
	}

	return nil
}

// restConfig builds the client configuration for the target, in memory,
// from the target alone: no kubeconfig file or environment is looked at
func restConfig(target Target) *rest.Config {
	return &rest.Config{
		Host:        target.Server,
		BearerToken: target.Token,
		TLSClientConfig: rest.TLSClientConfig{
			CAData: []byte(target.CA),
		},
		UserAgent: "kool-cloud-tunnel",
	}
}

// portForwardURL is the cluster API URL of the target pod's port-forward
func portForwardURL(target Target) (*url.URL, error) {
	u, err := url.Parse(target.Server)
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("bad cluster API address %q", target.Server)
	}

	u.Path = strings.TrimSuffix(u.Path, "/") + fmt.Sprintf("/api/v1/namespaces/%s/pods/%s/portforward",
		url.PathEscape(target.Namespace), url.PathEscape(target.Pod))

	return u, nil
}

func (f *kubeForwarder) Connect(ctx context.Context, target Target) (<-chan struct{}, error) {
	conn, err := dialPod(ctx, target)
	if err != nil {
		return nil, err
	}

	f.mu.Lock()
	previous := f.conn
	f.conn, f.port = conn, target.Port
	f.mu.Unlock()

	if previous != nil {
		_ = previous.Close()
	}

	lost := make(chan struct{})
	go func() {
		<-conn.CloseChan()
		close(lost)
	}()

	return lost, nil
}

// dialPod opens a port-forward connection to the target pod
func dialPod(ctx context.Context, target Target) (httpstream.Connection, error) {
	if err := validateTarget(target); err != nil {
		return nil, err
	}

	pfURL, err := portForwardURL(target)
	if err != nil {
		return nil, err
	}

	transport, upgrader, err := spdy.RoundTripperFor(restConfig(target))
	if err != nil {
		return nil, fmt.Errorf("bad cluster API credentials: %v", err)
	}

	ctx, cancel := context.WithTimeout(ctx, dialTimeout)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, pfURL.String(), nil)
	if err != nil {
		return nil, err
	}

	client := &http.Client{
		Transport: transport,
		// never follow a redirect: the transport would send the bearer
		// token along to wherever it points
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	conn, protocol, err := spdy.NegotiateStreaming(upgrader, client, req, portForwardProtocol)
	if err != nil {
		return nil, fmt.Errorf("can't connect to the pod: %v", err)
	}

	if protocol != portForwardProtocol {
		_ = conn.Close()
		return nil, fmt.Errorf("can't connect to the pod: the cluster API answered protocol %q, not %q", protocol, portForwardProtocol)
	}

	return conn, nil
}

func (f *kubeForwarder) Forward(local net.Conn) error {
	f.mu.Lock()
	conn, port := f.conn, f.port
	requestID := f.requestID
	f.requestID++
	f.mu.Unlock()

	if conn == nil {
		return ErrNotConnected
	}

	select {
	case <-conn.CloseChan():
		return ErrNotConnected
	default:
	}

	headers := http.Header{}
	headers.Set(headerStreamType, streamTypeError)
	headers.Set(headerPort, strconv.Itoa(port))
	headers.Set(headerRequestID, strconv.Itoa(requestID))

	errorStream, err := conn.CreateStream(headers)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("%w: %v", ErrNotConnected, err)
	}
	// nothing is written to the error stream
	_ = errorStream.Close()
	defer conn.RemoveStreams(errorStream)

	remoteErr := make(chan error, 1)
	go func() {
		message, err := io.ReadAll(errorStream)
		switch {
		case err != nil:
			remoteErr <- fmt.Errorf("error stream: %v", err)
		case len(message) > 0:
			remoteErr <- errors.New(string(message))
		default:
			remoteErr <- nil
		}
	}()

	headers.Set(headerStreamType, streamTypeData)
	dataStream, err := conn.CreateStream(headers)
	if err != nil {
		_ = conn.Close()
		return fmt.Errorf("%w: %v", ErrNotConnected, err)
	}
	defer conn.RemoveStreams(dataStream)

	var (
		remoteDone = make(chan struct{})
		localDone  = make(chan struct{})
	)

	go func() {
		// remote -> local
		_, _ = io.Copy(local, dataStream)
		close(remoteDone)
	}()

	go func() {
		// local -> remote; closing tells the pod nothing more is coming
		defer func() { _ = dataStream.Close() }()
		if _, err := io.Copy(dataStream, local); err != nil {
			close(localDone)
		}
	}()

	select {
	case <-remoteDone:
	case <-localDone:
	}

	// discard unsent data, otherwise it could block reading the error stream
	_ = dataStream.Reset()

	if err := <-remoteErr; err != nil {
		// as kubectl does: the connection is not trusted after an error, so
		// it is closed - taking along the other local connections sharing
		// it, which then reconnect
		_ = conn.Close()
		return fmt.Errorf("forwarding to port %d: %v", port, err)
	}

	return nil
}

func (f *kubeForwarder) Close() error {
	f.mu.Lock()
	conn := f.conn
	f.conn = nil
	f.mu.Unlock()

	if conn != nil {
		return conn.Close()
	}

	return nil
}
