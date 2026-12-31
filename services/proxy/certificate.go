package proxy

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"math/big"
	"os"
	"path/filepath"
	"time"
)

func issue(hosts []string, ca *tls.Certificate) ([]byte, []byte, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, err
	}
	serial, err := rand.Int(rand.Reader, new(big.Int).Lsh(big.NewInt(1), 128))
	if err != nil {
		return nil, nil, err
	}
	now := time.Now()
	cert := &x509.Certificate{SerialNumber: serial, Subject: pkix.Name{CommonName: "Kool development"}, DNSNames: hosts, NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(0, 3, 0), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}
	parent, signer := cert, key
	if ca == nil {
		cert.Subject.CommonName = "Kool development root CA"
		cert.IsCA = true
		cert.MaxPathLenZero = true
		cert.KeyUsage |= x509.KeyUsageCertSign
		cert.NotAfter = now.AddDate(5, 0, 0)
	} else {
		parent = ca.Leaf
		var ok bool
		signer, ok = ca.PrivateKey.(*ecdsa.PrivateKey)
		if !ok || parent == nil || !parent.IsCA || parent.NotAfter.Before(now) {
			return nil, nil, errors.New("invalid or expired Kool CA")
		}
	}
	der, err := x509.CreateCertificate(rand.Reader, cert, parent, &key.PublicKey, signer)
	if err != nil {
		return nil, nil, err
	}
	raw, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		return nil, nil, err
	}
	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: raw}), nil
}

func leaf(root string, hosts []string) ([]byte, []byte, error) {
	crt, key := filepath.Join(root, "ca.crt"), filepath.Join(root, "ca.key")
	if _, err := os.Lstat(crt); errors.Is(err, os.ErrNotExist) {
		c, k, e := issue(nil, nil)
		if e != nil {
			return nil, nil, e
		}
		if _, e = os.Lstat(key); !errors.Is(e, os.ErrNotExist) {
			return nil, nil, errors.New("existing CA key without certificate")
		}
		if e = publish(key, k); e != nil {
			return nil, nil, e
		}
		if e = publish(crt, c); e != nil {
			return nil, nil, e
		}
	}
	ca, err := tls.LoadX509KeyPair(crt, key)
	if err != nil {
		return nil, nil, err
	}
	return issue(hosts, &ca)
}
