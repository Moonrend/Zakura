package localpki

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// This independent client-only trust anchor never signs Compose, server or CA
// identities. In particular, do not mount the offline installation CA online.
type DeviceIssuer struct {
	pair        tls.Certificate
	ServerRoots []byte
}

func provisionDeviceIssuer(dir string, now time.Time) error {
	path := filepath.Join(dir, "server", "device-issuer.pem")
	// The offline volume pins the public issuer to detect an incomplete restore.
	pin := filepath.Join(dir, "issuer", "device-issuer.crt")
	expected, readErr := os.ReadFile(pin)
	if readErr != nil && !errors.Is(readErr, os.ErrNotExist) {
		return readErr
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		if readErr == nil {
			return errors.New("missing device issuer; restore the server volume")
		}
		tmpl := &x509.Certificate{Subject: pkix.Name{CommonName: "Zakura device issuer"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(5, 0, 0), BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}
		if err := issue(path, tmpl, nil, 0600); err != nil {
			return err
		}
	}
	d, err := LoadDeviceIssuer(path, "")
	if err != nil {
		return err
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d.Authority().Raw})
	if readErr != nil {
		return writeFile(pin, public, 0600)
	}
	if !bytes.Equal(expected, public) {
		return errors.New("unexpected device issuer; check volume bindings")
	}
	return nil
}

func LoadDeviceIssuer(path, roots string) (*DeviceIssuer, error) {
	pair, err := tls.LoadX509KeyPair(path, path)
	if err != nil {
		return nil, err
	}
	c := pair.Leaf
	if len(pair.Certificate) != 1 || !c.IsCA || !c.MaxPathLenZero || c.KeyUsage != x509.KeyUsageCertSign || len(c.ExtKeyUsage) != 1 || c.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth || len(c.UnknownExtKeyUsage) != 0 || c.CheckSignatureFrom(c) != nil || time.Now().Before(c.NotBefore) || time.Until(c.NotAfter) < 30*24*time.Hour {
		return nil, errors.New("expected a dedicated self-signed clientAuth-only device CA with pathLen=0 and at least 30 days remaining")
	}
	d := &DeviceIssuer{pair: pair}
	if roots != "" {
		raw, err := os.ReadFile(roots)
		if err != nil {
			return nil, err
		}
		// Re-encode only parsed public CA certificates. Never echo a PEM bundle
		// (which could accidentally include a private key) into a response.
		for len(raw) > 0 {
			block, rest := pem.Decode(raw)
			if block == nil {
				break
			}
			raw = rest
			ca, err := x509.ParseCertificate(block.Bytes)
			if block.Type != "CERTIFICATE" || err != nil || !ca.IsCA {
				return nil, errors.New("invalid runner server CA")
			}
			d.ServerRoots = append(d.ServerRoots, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Raw})...)
		}
		if len(d.ServerRoots) == 0 || len(d.ServerRoots) > 16<<10 {
			return nil, errors.New("empty or oversized runner server CA")
		}
	}
	return d, nil
}
func (d *DeviceIssuer) Authority() *x509.Certificate { return d.pair.Leaf }

var nodeID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)

// Only accept an empty-subject, extension-free proof of possession. Neither
// names, usages, serial numbers nor validity come from the device.
func (d *DeviceIssuer) Sign(id string, der []byte, previous *x509.Certificate) ([]byte, error) {
	csr, err := x509.ParseCertificateRequest(der)
	if err != nil || !nodeID.MatchString(id) || len(csr.RawSubject) != 2 || len(csr.Extensions) != 0 || len(csr.Attributes) != 0 || csr.SignatureAlgorithm != x509.ECDSAWithSHA256 {
		return nil, errors.New("invalid device CSR")
	}
	pub, ok := csr.PublicKey.(*ecdsa.PublicKey)
	if !ok || pub.Curve != elliptic.P256() || csr.CheckSignature() != nil || previous != nil && !pub.Equal(previous.PublicKey) {
		return nil, errors.New("invalid device key")
	}
	now := time.Now()
	if now.Before(d.pair.Leaf.NotBefore) || time.Until(d.pair.Leaf.NotAfter) < 30*24*time.Hour {
		return nil, errors.New("device CA needs rotation")
	}
	leaf := &x509.Certificate{NotBefore: now.Add(-time.Minute), NotAfter: now.Add(30 * 24 * time.Hour), BasicConstraintsValid: true, KeyUsage: x509.KeyUsageDigitalSignature, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, URIs: []*url.URL{{Scheme: "spiffe", Host: "zakura", Path: "/node/" + id}}}
	return x509.CreateCertificate(rand.Reader, leaf, d.pair.Leaf, pub, d.pair.PrivateKey)
}
