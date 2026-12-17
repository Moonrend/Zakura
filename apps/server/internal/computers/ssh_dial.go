package computers

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"net"
	"net/netip"
	"strings"
	"time"

	"golang.org/x/crypto/ssh"
)

// SSHDialConfig carries everything DialSSH needs for a single host-key-pinned
// connection. PrivateKey and HostKeyFingerprint are secrets: never log them, and
// never surface them in an error.
type SSHDialConfig struct {
	Host               string
	Port               string
	User               string
	PrivateKey         string
	HostKeyFingerprint string
	AllowPrivate       bool
}

var nonPublicSSHPrefixes = []netip.Prefix{
	netip.MustParsePrefix("0.0.0.0/8"),
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("192.0.0.0/24"),
	netip.MustParsePrefix("192.0.2.0/24"),
	netip.MustParsePrefix("192.88.99.0/24"),
	netip.MustParsePrefix("198.18.0.0/15"),
	netip.MustParsePrefix("198.51.100.0/24"),
	netip.MustParsePrefix("203.0.113.0/24"),
	netip.MustParsePrefix("240.0.0.0/4"),
	netip.MustParsePrefix("::/96"),
	netip.MustParsePrefix("64:ff9b::/96"),
	netip.MustParsePrefix("64:ff9b:1::/48"),
	netip.MustParsePrefix("100::/64"),
	netip.MustParsePrefix("2001::/32"),
	netip.MustParsePrefix("2001:2::/48"),
	netip.MustParsePrefix("2001:db8::/32"),
	netip.MustParsePrefix("2001:10::/28"),
	netip.MustParsePrefix("2001:20::/28"),
	netip.MustParsePrefix("2002::/16"),
	netip.MustParsePrefix("3fff::/20"),
	netip.MustParsePrefix("5f00::/16"),
	netip.MustParsePrefix("fec0::/10"),
}

func isAllowedSSHIP(addr netip.Addr, allowPrivate bool) bool {
	if !addr.IsValid() || addr.Zone() != "" {
		return false
	}
	addr = addr.Unmap()
	if addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr.IsLinkLocalMulticast() {
		return false
	}
	if allowPrivate {
		return true
	}
	if !addr.IsGlobalUnicast() || addr.IsPrivate() || addr.IsLoopback() {
		return false
	}
	for _, prefix := range nonPublicSSHPrefixes {
		if prefix.Contains(addr) {
			return false
		}
	}
	return true
}

func dialValidatedSSHConn(ctx context.Context, cfg SSHDialConfig) (net.Conn, string, error) {
	host := strings.TrimSpace(cfg.Host)
	if host == "" || strings.HasPrefix(host, "-") || strings.ContainsAny(host, "/\\@ \t\r\n\x00") {
		return nil, "", errors.New("ssh target address is not allowed")
	}
	lowerHost := strings.TrimSuffix(strings.ToLower(host), ".")
	if !cfg.AllowPrivate && (lowerHost == "localhost" || strings.HasSuffix(lowerHost, ".localhost") || strings.HasSuffix(lowerHost, ".local") || strings.HasSuffix(lowerHost, ".internal")) {
		return nil, "", errors.New("ssh target address is not allowed")
	}
	var addrs []netip.Addr
	if ip, err := netip.ParseAddr(host); err == nil {
		addrs = []netip.Addr{ip}
	} else {
		resolved, err := net.DefaultResolver.LookupNetIP(ctx, "ip", host)
		if err != nil || len(resolved) == 0 {
			return nil, "", errors.New("ssh connection failed")
		}
		addrs = resolved
	}
	for _, ip := range addrs {
		if !isAllowedSSHIP(ip, cfg.AllowPrivate) {
			return nil, "", errors.New("ssh target address is not allowed")
		}
	}
	dialer := net.Dialer{Timeout: 15 * time.Second}
	var conn net.Conn
	var dialErr error
	for _, ip := range addrs {
		target := net.JoinHostPort(ip.Unmap().String(), cfg.Port)
		conn, dialErr = dialer.DialContext(ctx, "tcp", target)
		if dialErr == nil {
			return conn, net.JoinHostPort(host, cfg.Port), nil
		}
	}
	return nil, "", errors.New("ssh connection failed")
}

// SSHFingerprint renders an OpenSSH SHA256 host key fingerprint, "SHA256:"
// followed by the unpadded standard-base64 SHA-256 digest of the wire key.
func SSHFingerprint(key ssh.PublicKey) string {
	sum := sha256.Sum256(key.Marshal())
	return "SHA256:" + base64.RawStdEncoding.EncodeToString(sum[:])
}

// DialSSH opens an SSH client that trusts only the configured host key. The
// fingerprint is verified against the key offered during the handshake; a
// mismatch aborts before authentication. User, port and the fixed verification
// strategy are chosen by the caller (the provider owns its own defaults).
func DialSSH(ctx context.Context, cfg SSHDialConfig) (*ssh.Client, error) {
	signer, err := ssh.ParsePrivateKey([]byte(cfg.PrivateKey))
	if err != nil {
		// Encrypted or malformed keys both fail here; the message never echoes input.
		return nil, errors.New("ssh private key could not be parsed")
	}
	want := strings.TrimSpace(cfg.HostKeyFingerprint)
	hostKeyCallback := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		if SSHFingerprint(key) != want {
			return errors.New("host key fingerprint mismatch")
		}
		return nil
	}
	config := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: hostKeyCallback,
		Timeout:         15 * time.Second,
	}
	conn, address, err := dialValidatedSSHConn(ctx, cfg)
	if err != nil {
		return nil, err
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		_ = conn.Close()
		return nil, err
	}
	return ssh.NewClient(sshConn, chans, reqs), nil
}

// DialSSHFirstUse is DialSSH with trust-on-first-use for providers whose host key
// cannot be known before the first connection (for example railway.new). An empty
// HostKeyFingerprint accepts the offered key exactly once and returns its
// fingerprint so the caller can persist it; a non-empty fingerprint pins and
// aborts on mismatch, identical to DialSSH. Keys and fingerprints are secrets.
func DialSSHFirstUse(ctx context.Context, cfg SSHDialConfig) (*ssh.Client, string, error) {
	signer, err := ssh.ParsePrivateKey([]byte(cfg.PrivateKey))
	if err != nil {
		return nil, "", errors.New("ssh private key could not be parsed")
	}
	want := strings.TrimSpace(cfg.HostKeyFingerprint)
	observed := ""
	hostKeyCallback := func(_ string, _ net.Addr, key ssh.PublicKey) error {
		observed = SSHFingerprint(key)
		if want != "" && observed != want {
			return errors.New("host key fingerprint mismatch")
		}
		return nil
	}
	config := &ssh.ClientConfig{
		User:            cfg.User,
		Auth:            []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback: hostKeyCallback,
		Timeout:         15 * time.Second,
	}
	conn, address, err := dialValidatedSSHConn(ctx, cfg)
	if err != nil {
		return nil, "", err
	}
	sshConn, chans, reqs, err := ssh.NewClientConn(conn, address, config)
	if err != nil {
		_ = conn.Close()
		return nil, "", err
	}
	return ssh.NewClient(sshConn, chans, reqs), observed, nil
}
