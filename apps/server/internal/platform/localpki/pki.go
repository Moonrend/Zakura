// Package localpki provisions a private Compose installation. The issuer volume
// is mounted only by the offline, one-shot initializer, never by a TLS endpoint.
package localpki

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

func writeFile(path string, data []byte, mode os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".new-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if _, err = f.Write(data); err == nil {
		err = f.Chmod(mode)
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}

// Store a key and its certificate together to avoid a mismatched pair if the
// job is interrupted. Only ca.pem is distributed outside its endpoint volume.
func issue(path string, template *x509.Certificate, issuer *tls.Certificate, mode os.FileMode) error {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return err
	}
	parent, signer := template, any(key)
	if issuer != nil {
		parent, signer = issuer.Leaf, issuer.PrivateKey
	}
	der, err := x509.CreateCertificate(rand.Reader, template, parent, &key.PublicKey, signer)
	if err != nil {
		return err
	}
	pk, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return err
	}
	bundle := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	bundle = append(bundle, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: pk})...)
	return writeFile(path, bundle, mode)
}

func Provision(dir, installation string, renew bool) error {
	now := time.Now()
	var external string
	if endpoint := os.Getenv("ZAKURA_RUNNER_URL"); endpoint != "" {
		u, err := url.Parse(endpoint)
		if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(u.Hostname(), "*%") {
			return errors.New("invalid runner URL")
		}
		external = u.Hostname()
	}
	// Validate the installation binding before rotating any other endpoint.
	roles := []string{"node", "server", "web", "postgres", "redis"}
	issuerPath := filepath.Join(dir, "issuer", "authority.pem")
	if _, err := os.Stat(issuerPath); errors.Is(err, os.ErrNotExist) {
		for _, role := range roles {
			if _, e := os.Stat(filepath.Join(dir, role, "ca.pem")); !errors.Is(e, os.ErrNotExist) {
				return errors.New("missing existing TLS authority; restore the issuer volume")
			}
		}
		template := &x509.Certificate{Subject: pkix.Name{CommonName: "Zakura local CA"}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(5, 0, 0), BasicConstraintsValid: true, IsCA: true, MaxPathLenZero: true, KeyUsage: x509.KeyUsageCertSign}
		if err := issue(issuerPath, template, nil, 0600); err != nil {
			return err
		}
	}
	ca, err := tls.LoadX509KeyPair(issuerPath, issuerPath)
	if err != nil {
		return err
	}
	if !ca.Leaf.IsCA || ca.Leaf.NotAfter.Before(now.AddDate(0, 0, 90)) {
		return errors.New("local TLS authority requires replacement")
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: ca.Certificate[0]})
	for _, role := range roles {
		path := filepath.Join(dir, role, "identity.pem")
		mode := os.FileMode(0600)
		if role == "web" {
			mode = 0640
		}
		leaf := &x509.Certificate{Subject: pkix.Name{CommonName: role}, NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(0, 0, 90), KeyUsage: x509.KeyUsageDigitalSignature}
		if role == "node" {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
			leaf.URIs = []*url.URL{{Scheme: "spiffe", Host: "zakura", Path: "/installation/" + installation}}
		} else {
			leaf.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
			leaf.DNSNames = []string{role}
			if role == "server" {
				leaf.DNSNames = append(leaf.DNSNames, "host.docker.internal")
				if external != "" && external != "localhost" {
					if ip := net.ParseIP(external); ip != nil {
						leaf.IPAddresses = append(leaf.IPAddresses, ip)
					} else {
						leaf.DNSNames = append(leaf.DNSNames, external)
					}
				}
			}
			if role == "web" || role == "server" {
				leaf.DNSNames = append(leaf.DNSNames, "localhost")
				leaf.IPAddresses = append(leaf.IPAddresses, net.IPv4(127, 0, 0, 1), net.IPv6loopback)
			}
		}
		old, err := tls.LoadX509KeyPair(path, path)
		if err == nil {
			if old.Leaf.CheckSignatureFrom(ca.Leaf) != nil || old.Leaf.Subject.CommonName != role || role == "node" && (len(old.Leaf.URIs) != 1 || old.Leaf.URIs[0].String() != leaf.URIs[0].String()) {
				return fmt.Errorf("unexpected %s identity; check volume bindings", role)
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err != nil || renew || role == "server" && external != "" && old.Leaf.VerifyHostname(external) != nil || old.Leaf.NotAfter.Before(now.AddDate(0, 0, 30)) {
			if err := issue(path, leaf, &ca, mode); err != nil {
				return err
			}
		}
		if err := writeFile(filepath.Join(dir, role, "ca.pem"), public, 0644); err != nil {
			return err
		}
	}
	return provisionDeviceIssuer(dir, now)
}
