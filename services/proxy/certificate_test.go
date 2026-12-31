package proxy

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
)

func TestDevelopmentCertificate(t *testing.T) {
	root := t.TempDir()
	cert, key, err := leaf(root, []string{"demo.test", "*.demo.test"})
	if err != nil {
		t.Fatal(err)
	}
	pair, err := tls.X509KeyPair(cert, key)
	if err != nil {
		t.Fatal(err)
	}
	ca, err := os.ReadFile(filepath.Join(root, "ca.crt"))
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(ca) {
		t.Fatal("missing CA")
	}
	if _, err = pair.Leaf.Verify(x509.VerifyOptions{Roots: pool, DNSName: "app.demo.test"}); err != nil {
		t.Fatal(err)
	}
}
