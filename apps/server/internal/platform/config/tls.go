package config

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"math/big"
	"net"
	"net/url"
	"os"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/transport"
)

// ValidRedisURL also checks existing sealed settings before the first dial.
// go-redis supports disabling peer verification through a URL option.
func ValidRedisURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.Fragment != "" {
		return false
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || q.Has("skip_verify") {
		return false
	}
	return u.Scheme == "rediss" || u.Scheme == "redis" && transport.AllowHTTP(u)
}

// No proxy header is a substitute for a TLS connection. The node listener has
// its own verifier so that an ordinary HTTPS proxy cannot assert node identity.
func (c Config) Listeners() ([]net.Listener, error) {
	if c.DevHTTP {
		host, _, err := net.SplitHostPort(c.ListenAddr)
		if err != nil || !transport.Loopback(host) || net.ParseIP(host) == nil || c.RunnerURL != "" || os.Getenv("ZAKURA_TLS_CERT_FILE") != "" || os.Getenv("ZAKURA_TLS_KEY_FILE") != "" || os.Getenv("ZAKURA_RUNNER_CA_FILE") != "" {
			return nil, errors.New("ZAKURA_DEV_HTTP requires a numeric loopback listener and no TLS settings")
		}
		l, err := net.Listen("tcp", c.ListenAddr)
		if err != nil {
			return nil, err
		}
		return []net.Listener{l}, nil
	}
	cert, err := tls.LoadX509KeyPair(os.Getenv("ZAKURA_TLS_CERT_FILE"), os.Getenv("ZAKURA_TLS_KEY_FILE"))
	if err != nil {
		return nil, errors.New("invalid ZAKURA_TLS_CERT_FILE or ZAKURA_TLS_KEY_FILE")
	}
	public := &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13, NextProtos: []string{"http/1.1"}}
	ca := os.Getenv("ZAKURA_RUNNER_CA_FILE")
	if (ca == "") != (c.RunnerURL == "") || ca == "" && (os.Getenv("ZAKURA_NODE_BOOTSTRAP_DIR") != "" || os.Getenv("ZAKURA_RUNNER_LISTEN_ADDR") != "") {
		return nil, errors.New("configure both ZAKURA_RUNNER_URL and ZAKURA_RUNNER_CA_FILE for the node listener")
	}
	api, err := tls.Listen("tcp", c.ListenAddr, public)
	if err != nil {
		return nil, err
	}
	if ca == "" {
		return []net.Listener{api}, nil
	}
	node, err := RunnerTLS(public, ca, os.Getenv("ZAKURA_RUNNER_REVOKED_SERIALS"))
	if err != nil {
		api.Close()
		return nil, err
	}
	if d := c.DeviceIssuer; d != nil {
		u, _ := url.Parse(c.RunnerURL)
		opts := x509.VerifyOptions{DNSName: u.Hostname(), Intermediates: x509.NewCertPool()}
		if len(d.ServerRoots) > 0 {
			opts.Roots = x509.NewCertPool()
			opts.Roots.AppendCertsFromPEM(d.ServerRoots)
		}
		for _, der := range cert.Certificate[1:] {
			intermediate, e := x509.ParseCertificate(der)
			if e != nil {
				api.Close()
				return nil, e
			}
			opts.Intermediates.AddCert(intermediate)
		}
		if _, e := cert.Leaf.Verify(opts); e != nil {
			api.Close()
			return nil, e
		}
		node.ClientCAs.AddCert(d.Authority())
		verify := node.VerifyConnection
		node.VerifyConnection = func(cs tls.ConnectionState) error {
			if err := verify(cs); err != nil {
				return err
			}
			chain := cs.VerifiedChains[0]
			leaf := chain[0]
			if chain[len(chain)-1].Equal(d.Authority()) && (len(chain) != 2 || len(leaf.URIs) != 1 || !strings.HasPrefix(leaf.URIs[0].String(), "spiffe://zakura/node/")) {
				return errors.New("device issuer cannot authenticate managed installations")
			}
			return nil
		}
	}
	hub, err := tls.Listen("tcp", env("ZAKURA_RUNNER_LISTEN_ADDR", ":8788"), node)
	if err != nil {
		api.Close()
		return nil, err
	}
	return []net.Listener{api, hub}, nil
}

func RunnerTLS(base *tls.Config, ca, revoked string) (*tls.Config, error) {
	roots, err := transport.Roots(ca)
	if err != nil {
		return nil, err
	}
	blocked := make(map[string]bool)
	if strings.TrimSpace(revoked) != "" {
		for _, serial := range strings.Split(revoked, ",") {
			n, ok := new(big.Int).SetString(strings.TrimSpace(serial), 16)
			if !ok || n.Sign() <= 0 {
				return nil, errors.New("invalid revoked node certificate serial (expected hex)")
			}
			blocked[n.Text(16)] = true
		}
	}
	cfg := base.Clone()
	cfg.MinVersion = tls.VersionTLS13
	cfg.ClientAuth = tls.RequireAndVerifyClientCert
	cfg.ClientCAs = roots
	cfg.SessionTicketsDisabled = true
	cfg.VerifyConnection = func(cs tls.ConnectionState) error {
		if len(cs.VerifiedChains) == 0 || blocked[cs.PeerCertificates[0].SerialNumber.Text(16)] {
			return errors.New("node certificate denied")
		}
		return nil
	}
	return cfg, nil
}
