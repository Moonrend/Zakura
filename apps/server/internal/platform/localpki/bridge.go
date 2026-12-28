package localpki

import (
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"net"
	"os"
	"path/filepath"
	"time"
)

const BridgeDir = "/tmp/zakura-bridge-tls"
const BridgePublic = BridgeDir + "/server.crt"

// One private identity per disposable stdio container. Only the public leaf is
// read by the control plane, over the already authenticated runner session.
func Bridge(dir, address string) (*tls.Config, error) {
	ip := net.ParseIP(address)
	if ip == nil {
		return nil, errors.New("MCP_TLS_IP must be the runner's published IP")
	}
	path := filepath.Join(dir, "identity.pem")
	if err := os.Mkdir(dir, 0700); err == nil {
		now := time.Now()
		leaf := &x509.Certificate{
			Subject:   pkix.Name{CommonName: "Zakura stdio bridge"},
			NotBefore: now.Add(-5 * time.Minute), NotAfter: now.AddDate(0, 0, 90),
			IPAddresses: []net.IP{ip}, KeyUsage: x509.KeyUsageDigitalSignature,
			ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		}
		if err := issue(path, leaf, nil, 0600); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	pair, err := tls.LoadX509KeyPair(path, path)
	if err != nil {
		return nil, err
	}
	if pair.Leaf.VerifyHostname(address) != nil || !time.Now().Before(pair.Leaf.NotAfter) {
		return nil, errors.New("reprovision expired or moved stdio bridge")
	}
	if err = writeFile(filepath.Join(dir, "server.crt"), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: pair.Certificate[0]}), 0600); err != nil {
		return nil, err
	}
	return &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{pair}}, nil
}
