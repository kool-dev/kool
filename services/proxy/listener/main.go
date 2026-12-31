// Standalone listener. Only the port's read-only directory is mounted.
package main

import (
	"crypto/tls"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

type entry struct {
	Hosts            []string
	Address          string
	Certificate, Key []byte
}

type target struct {
	proxy *httputil.ReverseProxy
	cert  *tls.Certificate
}

type listener struct {
	sync.Mutex
	path  string
	last  os.FileInfo
	hosts map[string]*target
}

func (l *listener) reload(info os.FileInfo) error {
	data, err := os.ReadFile(l.path)
	if err != nil {
		return err
	}
	var rows []entry
	if len(data) > 0 {
		if err = json.Unmarshal(data, &rows); err != nil {
			return err
		}
	}
	hosts := map[string]*target{}
	for _, row := range rows {
		upstream := &url.URL{Scheme: "http", Host: row.Address}
		t := &target{proxy: &httputil.ReverseProxy{Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(upstream)
			p.Out.Host = p.In.Host
			p.SetXForwarded()
		}}}
		if len(row.Certificate) > 0 {
			cert, e := tls.X509KeyPair(row.Certificate, row.Key)
			if e != nil {
				return e
			}
			t.cert = &cert
		}
		for _, host := range row.Hosts {
			hosts[normalize(host)] = t
		}
	}
	l.hosts, l.last = hosts, info
	return nil
}

func normalize(host string) string {
	if h, _, e := net.SplitHostPort(host); e == nil {
		host = h
	}
	return strings.ToLower(strings.TrimSuffix(host, "."))
}

func (l *listener) lookup(host string) *target {
	l.Lock()
	defer l.Unlock()
	info, err := os.Stat(l.path)
	if err != nil {
		log.Print(err)
		return nil
	}
	if l.last == nil || !os.SameFile(info, l.last) || !l.last.ModTime().Equal(info.ModTime()) {
		if err = l.reload(info); err != nil {
			log.Print(err)
			return nil
		}
	}
	host = normalize(host)
	if t := l.hosts[host]; t != nil {
		return t
	}
	if _, domain, ok := strings.Cut(host, "."); ok {
		return l.hosts["*."+domain]
	}
	return nil
}

func (l *listener) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	t := l.lookup(r.Host)
	if t == nil || (r.TLS != nil) != (t.cert != nil) {
		http.NotFound(w, r)
		return
	}
	t.proxy.ServeHTTP(w, r)
}

func main() {
	l := &listener{path: "/routes/table"}
	s := &http.Server{Addr: ":8080", Handler: l, ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 90 * time.Second}
	if os.Getenv("HTTPS") == "true" {
		s.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS13, GetCertificate: func(hello *tls.ClientHelloInfo) (*tls.Certificate, error) {
			if t := l.lookup(hello.ServerName); t != nil && t.cert != nil {
				return t.cert, nil
			}
			return nil, errors.New("unregistered server name")
		}}
		log.Fatal(s.ListenAndServeTLS("", ""))
	}
	log.Fatal(s.ListenAndServe())
}
