package tunnel

import (
	"context"
	"encoding/json"
	"fmt"
	"kool-dev/kool/services/cloud/api"
	"net"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// maskedPassword stands for the password in a URL unless --show-password
const maskedPassword = "****"

// resolveTimeout bounds checking that Host resolves to 127.0.0.1
const resolveTimeout = 2 * time.Second

// Info is the connection details of an open tunnel, as --json prints them
type Info struct {
	SessionID    string     `json:"session_id"`
	Host         string     `json:"host"`
	Port         int        `json:"port"`
	LocalAddress string     `json:"local_address"`
	URL          string     `json:"url"`
	Scheme       *string    `json:"scheme"`
	Username     *string    `json:"username"`
	Password     *string    `json:"password,omitempty"`
	Database     *string    `json:"database"`
	Engine       *string    `json:"engine"`
	Target       InfoTarget `json:"target"`
	ExpiresAt    string     `json:"expires_at"`
}

// InfoTarget is what the tunnel reaches
type InfoTarget struct {
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	RemotePort int    `json:"remote_port"`
}

// hostFor tells the host to print: Host when it resolves to 127.0.0.1 and
// nothing else, otherwise 127.0.0.1 itself
func hostFor(ctx context.Context, resolve Resolver) (string, bool) {
	ctx, cancel := context.WithTimeout(ctx, resolveTimeout)
	defer cancel()

	addresses, err := resolve(ctx, Host)
	if err != nil || len(addresses) == 0 {
		return loopback, false
	}

	// every address must be 127.0.0.1, the only one the tunnel listens
	// on: any other, ::1 included, could send a client elsewhere
	for _, address := range addresses {
		if address != loopback {
			return loopback, false
		}
	}

	return Host, true
}

// connectionURL builds {scheme}://{user}:{password}@{host}:{port}/{database},
// leaving out the missing parts; host:port alone for a non-database target
func connectionURL(conn *api.TunnelConnection, host string, port int, showPassword bool) string {
	address := net.JoinHostPort(host, strconv.Itoa(port))

	if conn == nil || conn.Scheme == "" {
		return address
	}

	var b strings.Builder
	b.WriteString(conn.Scheme)
	b.WriteString("://")

	if conn.Username != "" || conn.Password != "" {
		b.WriteString(url.User(conn.Username).String())
		if conn.Password != "" {
			b.WriteString(":")
			if showPassword {
				// escaped as userinfo; the user part is escaped already
				b.WriteString(strings.TrimPrefix(url.UserPassword("", conn.Password).String(), ":"))
			} else {
				b.WriteString(maskedPassword)
			}
		}
		b.WriteString("@")
	}

	b.WriteString(address)

	if conn.Database != "" {
		b.WriteString("/")
		b.WriteString(url.PathEscape(conn.Database))
	}

	return b.String()
}

func optional(value string) *string {
	if value == "" {
		return nil
	}

	return &value
}

// info gathers the connection details of the open tunnel
func (r *runner) info(host string, port int) Info {
	var (
		session = r.session
		conn    = session.Connection
		info    = Info{
			SessionID:    session.ID,
			Host:         host,
			Port:         port,
			LocalAddress: net.JoinHostPort(loopback, strconv.Itoa(port)),
			URL:          connectionURL(conn, host, port, r.o.ShowPassword),
			Engine:       optional(session.Target.Engine),
			Target: InfoTarget{
				Kind:       session.Target.Kind,
				Name:       session.Target.Name,
				RemotePort: session.Target.RemotePort,
			},
			ExpiresAt: session.ExpiresAt,
		}
	)

	if conn != nil {
		info.Scheme = optional(conn.Scheme)
		info.Username = optional(conn.Username)
		info.Database = optional(conn.Database)
		if r.o.ShowPassword {
			info.Password = optional(conn.Password)
		}
	}

	return info
}

// tlsHint tells how to use TLS through the tunnel, for database engines
// that speak it
func tlsHint(engine string) string {
	switch strings.ToLower(engine) {
	case "mysql", "mariadb":
		return "TLS works through the tunnel, but the server certificate won't match localhost: use ssl-mode=REQUIRED rather than VERIFY_IDENTITY."
	case "postgres", "postgresql", "pgsql":
		return "TLS works through the tunnel, but the server certificate won't match localhost: use sslmode=require rather than verify-full."
	}

	return ""
}

// printReady prints the connection details of the open tunnel: one JSON
// object on Out with --json, a human summary otherwise
func (r *runner) printReady(ctx context.Context, port int) {
	host, resolved := hostFor(ctx, r.o.Resolve)
	info := r.info(host, port)

	engine := r.session.Target.Engine
	if engine == "" && r.session.Connection != nil {
		engine = r.session.Connection.Scheme
	}

	var notes []string
	if !resolved {
		notes = append(notes, fmt.Sprintf("Note: %s doesn't resolve to %s from here, so %s is used instead.", Host, loopback, loopback))
	}
	if hint := tlsHint(engine); hint != "" {
		notes = append(notes, hint)
	}

	if r.o.JSON {
		raw, _ := json.Marshal(info)

		r.outMu.Lock()
		_, _ = fmt.Fprintln(r.o.Out, string(raw))
		r.outMu.Unlock()

		for _, note := range notes {
			r.progress("%s", note)
		}
		r.progress("Tunnel open on %s. Ctrl-C closes it.", info.LocalAddress)
		return
	}

	var b strings.Builder
	fmt.Fprintf(&b, "Tunnel to %s %q is open:\n\n", targetKind(r.session.Target), r.session.Target.Name)
	fmt.Fprintf(&b, "    %s\n\n", info.URL)
	for _, note := range notes {
		fmt.Fprintln(&b, note)
	}
	if !r.o.ShowPassword && r.session.Connection != nil && r.session.Connection.Password != "" {
		fmt.Fprintln(&b, "The password is masked; --show-password prints it.")
	}
	fmt.Fprintln(&b, "Ctrl-C closes it.")

	r.outMu.Lock()
	_, _ = fmt.Fprint(r.o.Out, b.String())
	r.outMu.Unlock()
}

func targetKind(target api.TunnelTarget) string {
	if target.Kind == "database" {
		return "database"
	}

	return "service"
}
