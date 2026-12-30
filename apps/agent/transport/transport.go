// Package transport defines the URL boundary shared by the node and control plane.
package transport

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"net/netip"
	"net/url"
	"os"
	"strconv"
	"strings"
)

func Loopback(host string) bool {
	ip, err := netip.ParseAddr(host)
	return strings.EqualFold(host, "localhost") || err == nil && ip.Unmap().IsLoopback()
}

// AllowHTTP never treats a private network or a forwarding header as local.
func AllowHTTP(u *url.URL) bool {
	return os.Getenv("ZAKURA_DEV_HTTP") == "1" && Loopback(u.Hostname())
}

// A bundled artifact may carry a short-lived signed ticket. Never follow a
// redirect with that capability, or accept credentials in the authority.
func ValidDownload(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "#\\") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && AllowHTTP(u))) {
		return false
	}
	query, err := url.ParseQuery(u.RawQuery)
	if err != nil {
		return false
	}
	for name := range query {
		if strings.EqualFold(name, "token") || strings.EqualFold(name, "access_token") {
			return false
		}
	}
	return true
}

// UpgradeRefused is a rejected WebSocket upgrade. Unlike library errors, it
// never includes the request URL, so it is safe to log.
type UpgradeRefused int

func (status UpgradeRefused) Error() string {
	return "websocket upgrade refused: HTTP " + strconv.Itoa(int(status))
}

func BaseURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || strings.ContainsAny(raw, "?#\\") ||
		(u.Scheme != "https" && !(u.Scheme == "http" && AllowHTTP(u))) {
		return nil, errors.New("expected HTTPS base URL without credentials, query or fragment")
	}
	return u, nil
}

// File roots replace, not extend, system trust for a private control plane.
func Roots(path string) (*x509.CertPool, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(b) {
		return nil, errors.New("invalid TLS trust bundle")
	}
	return pool, nil
}

// Load at connect time, not per frame. The HTTP and WebSocket dialers fill in
// ServerName from the URL. Never send the node identity to an update mirror.
func ClientTLS(control bool) (*tls.Config, error) {
	cfg := &tls.Config{MinVersion: tls.VersionTLS12}
	if path := os.Getenv("ZAKURA_AGENT_CA_FILE"); path != "" {
		roots, err := Roots(path)
		if err != nil {
			return nil, err
		}
		cfg.RootCAs = roots
	}
	if control {
		cfg.MinVersion = tls.VersionTLS13
		cert, key := os.Getenv("ZAKURA_AGENT_CERT_FILE"), os.Getenv("ZAKURA_AGENT_KEY_FILE")
		if cert != "" || key != "" {
			pair, err := tls.LoadX509KeyPair(cert, key)
			if err != nil {
				return nil, err
			}
			cfg.Certificates = []tls.Certificate{pair}
		}
	}
	return cfg, nil
}
