// Package device owns the unattended, non-Compose Runner identity. The record
// lives outside workspace storage and is never used as a wire format.
package device

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/install"
	"github.com/Moonrend/Zakura/apps/agent/internal/statefs"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/transport"
)

const filename = "identity.json"

var validID = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
var validGrant = regexp.MustCompile(`^ins_[0-9]+_[a-zA-Z0-9_-]{43}$`)

type Target struct{ Control, Server, ID, Kind string }

// MatchLegacy reads the old service definition, never its command line via argv.
// A matching executable name alone is insufficient to claim an old workspace.
func MatchLegacy(t Target, proof string, input io.Reader) bool {
	if t.validate() != nil || len(proof) != 64 {
		return false
	}
	raw, err := io.ReadAll(io.LimitReader(input, 65537))
	if err != nil || len(raw) > 65536 {
		return false
	}
	for _, token := range regexp.MustCompile(`rnr_[A-Za-z0-9_-]+`).FindAll(raw, -1) {
		hash := sha256.Sum256(token)
		if install.LegacyProof(t.ID, hex.EncodeToString(hash[:])) == proof {
			return true
		}
	}
	return false
}

type certificate struct {
	Certificate, Issuer, ServerRoots []byte
	TunnelServerName                 string `json:",omitempty"`
}
type record struct {
	Target
	PrivateKey   []byte
	Token, Grant string
	PendingToken string `json:",omitempty"`
	Issued       certificate
}

func (t Target) validate() error {
	for _, base := range []string{t.Control, t.Server} {
		if _, err := transport.BaseURL(base); err != nil || !strings.HasPrefix(base, "https://") {
			return errors.New("device endpoints require HTTPS")
		}
	}
	if !validID.MatchString(t.ID) || t.Kind != "computer" && t.Kind != "server" || t.Control == t.Server {
		return errors.New("invalid device target")
	}
	if strings.HasSuffix(t.Server, transport.DeviceTunnelPath) && t.Server != t.Control+transport.DeviceTunnelPath {
		return errors.New("device tunnel must use the control origin")
	}
	return nil
}

func locked(ctx context.Context, dir string, fn func(*os.Root, *record, bool) error) error {
	if !filepath.IsAbs(dir) {
		return errors.New("invalid device directory")
	}
	root, err := statefs.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, name := range []string{".", filename} {
		info, e := root.Lstat(name)
		if name == filename && errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			return errors.New("insecure device permissions")
		}
	}
	unlock, err := statefs.Lock(ctx, root)
	if err != nil {
		return err
	}
	defer unlock()
	var s record
	err = statefs.Read(root, filename, &s)
	if errors.Is(err, os.ErrNotExist) {
		return fn(root, &s, false)
	}
	if err != nil || s.validate() != nil || !strings.HasPrefix(s.Token, "rnr_") || len(s.Token) != 47 {
		return errors.New("invalid existing device identity")
	}
	if _, err = x509.ParseECPrivateKey(s.PrivateKey); err != nil {
		return errors.New("invalid device key")
	}
	return fn(root, &s, true)
}

// Prepare runs before replacing the binary or service. No grant is spent until
// the service has started and the key and independent runtime token are durable.
func Prepare(ctx context.Context, dir string, t Target, stdin io.Reader) error {
	if err := t.validate(); err != nil {
		return err
	}
	raw, err := io.ReadAll(io.LimitReader(stdin, 128))
	grant := strings.TrimSpace(string(raw))
	if err != nil || !validGrant.MatchString(grant) {
		return errors.New("invalid installation authorization")
	}
	return locked(ctx, dir, func(root *os.Root, s *record, exists bool) error {
		if exists {
			if s.Target != t {
				return errors.New("已存在其他设备身份，已停止安装")
			}
			if len(s.Issued.Certificate) > 0 {
				// An explicit new grant for this same target may have invalidated
				// the old runtime credential. Keep the old pair intact until CAS.
				if s.Grant == grant {
					return nil
				}
				if cfg, e := s.clientTLS(); e == nil && s.register(ctx, cfg) == nil {
					return nil
				}
				if s.PendingToken == "" {
					s.PendingToken = newToken()
				}
			}
		} else {
			key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
			if err != nil {
				return err
			}
			s.PrivateKey, err = x509.MarshalECPrivateKey(key)
			if err != nil {
				return err
			}
			s.Token = newToken()
			s.Target = t
		}
		s.Grant = grant
		return statefs.Write(root, filename, s, exists)
	})
}

func newToken() string {
	var token [32]byte
	rand.Read(token[:])
	return "rnr_" + base64.RawURLEncoding.EncodeToString(token[:])
}

func (s *record) register(ctx context.Context, cfg *tls.Config) error {
	return request(ctx, s.Server, "/api/runtime-nodes/register", "Bearer "+s.Token, cfg, map[string]string{"id": s.ID, "endpoint": "hub", "agentVersion": sys.Version}, nil)
}

// Check requires both the exact device identity and a live admitted Hub session.
// Registration alone succeeds even if the service never reached the Hub.
func Check(ctx context.Context, dir string, t Target) error {
	return locked(ctx, dir, func(_ *os.Root, s *record, exists bool) error {
		if !exists || s.Target != t || s.Grant != "" {
			return errors.New("no matching device")
		}
		cfg, err := s.clientTLS()
		if err != nil {
			return err
		}
		var reply struct {
			Node struct {
				ID, Kind   string
				Executable bool
			}
		}
		if err := request(ctx, s.Server, "/api/runtime-nodes/register", "Bearer "+s.Token, cfg, map[string]string{"id": s.ID, "endpoint": "hub", "agentVersion": sys.Version}, &reply); err != nil {
			return err
		}
		if !reply.Node.Executable || reply.Node.ID != s.ID || reply.Node.Kind != s.Kind {
			return errors.New("device is not connected")
		}
		return nil
	})
}

func (s *record) clientTLS() (*tls.Config, error) {
	leaf, err := x509.ParseCertificate(s.Issued.Certificate)
	if err != nil {
		return nil, err
	}
	ca, err := x509.ParseCertificate(s.Issued.Issuer)
	if err != nil {
		return nil, err
	}
	key, err := x509.ParseECPrivateKey(s.PrivateKey)
	if err != nil {
		return nil, err
	}
	if !key.PublicKey.Equal(leaf.PublicKey) || leaf.IsCA || len(leaf.URIs) != 1 || leaf.URIs[0].String() != "spiffe://zakura/node/"+s.ID || len(leaf.ExtKeyUsage) != 1 || leaf.ExtKeyUsage[0] != x509.ExtKeyUsageClientAuth {
		return nil, errors.New("device certificate mismatch")
	}
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	if _, err = leaf.Verify(x509.VerifyOptions{Roots: roots, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}}); err != nil {
		return nil, err
	}
	cfg := &tls.Config{MinVersion: tls.VersionTLS13, Certificates: []tls.Certificate{{Certificate: [][]byte{leaf.Raw}, PrivateKey: key, Leaf: leaf}}}
	if strings.HasSuffix(s.Server, transport.DeviceTunnelPath) {
		if s.Issued.TunnelServerName == "" || len(s.Issued.ServerRoots) == 0 {
			return nil, errors.New("missing tunnel server identity")
		}
		cfg.ServerName = s.Issued.TunnelServerName
	}
	if len(s.Issued.ServerRoots) > 0 {
		cfg.RootCAs = x509.NewCertPool()
		if !cfg.RootCAs.AppendCertsFromPEM(s.Issued.ServerRoots) {
			return nil, errors.New("invalid runner trust bundle")
		}
	}
	return cfg, nil
}

// Public bootstrap and recovery use only system trust. No node certificate or
// long-lived token goes to the public listener, even on a redirect.
func request(ctx context.Context, base, path, auth string, cfg *tls.Config, body any, out any) error {
	var buf bytes.Buffer
	method := "GET"
	if body != nil {
		method = "POST"
		if err := json.NewEncoder(&buf).Encode(body); err != nil {
			return err
		}
	}
	tr := &http.Transport{Proxy: sys.LoopbackAwareProxy, TLSClientConfig: cfg, DisableKeepAlives: true}
	if cfg != nil && strings.HasSuffix(base, transport.DeviceTunnelPath) {
		tr.Proxy = nil
		tr.DialContext = TunnelDialer(base, cfg)
		base = strings.TrimSuffix(base, transport.DeviceTunnelPath)
	}
	req, err := http.NewRequestWithContext(ctx, method, base+path, &buf)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Type", "application/json")
	client := &http.Client{Transport: tr, Timeout: 20 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("TLS connection failed: %T", err)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		return fmt.Errorf("device request refused (HTTP %d)", res.StatusCode)
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(io.LimitReader(res.Body, 32768)).Decode(out)
}

func (s *record) exchange(ctx context.Context, root *os.Root, current *tls.Config) error {
	key, err := x509.ParseECPrivateKey(s.PrivateKey)
	if err != nil {
		return err
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, &x509.CertificateRequest{}, key)
	if err != nil {
		return err
	}
	path := "/api/runtime-nodes/" + s.ID + "/certificate"
	token := s.Token
	if current == nil && s.PendingToken != "" {
		token = s.PendingToken
	}
	digest := sha256.Sum256([]byte(token))
	hash := hex.EncodeToString(digest[:])
	var got certificate
	if current == nil {
		err = request(ctx, s.Control, path, "Bearer "+s.Grant, nil, map[string]any{"csr": csr, "kind": s.Kind, "tokenHash": hash}, &got)
	} else {
		err = request(ctx, s.Server, path+"/renew", "Bearer "+s.Token, current, map[string]any{"csr": csr}, &got)
	}
	if err != nil {
		// CAS may have succeeded even if the response never reached us.
		proof := sha256.Sum256([]byte("runner-recovery-v1/" + s.ID + "/" + hash))
		got = certificate{}
		if request(ctx, s.Control, path, "Recovery "+hex.EncodeToString(proof[:]), nil, nil, &got) != nil || bytes.Equal(got.Certificate, s.Issued.Certificate) {
			return err
		}
	}
	next := *s
	next.Issued = got
	next.Grant = ""
	next.Token = token
	next.PendingToken = ""
	if _, err = next.clientTLS(); err != nil {
		return err
	}
	if err = statefs.Write(root, filename, &next, true); err != nil {
		return err
	}
	*s = next
	return nil
}

// Run retries interrupted enrollment, registers over mTLS and periodically
// rotates a busy connection, not just the next process start.
func Run(ctx context.Context, dir, server, kind string, serve func(context.Context, string, *tls.Config)) {
	delay := time.Second
	for ctx.Err() == nil {
		var s record
		var cfg *tls.Config
		retry := false
		err := locked(ctx, dir, func(root *os.Root, r *record, exists bool) error {
			if !exists || r.Server != server || r.Kind != kind {
				return errors.New("device identity unavailable for target")
			}
			if len(r.Issued.Certificate) == 0 || r.Grant != "" {
				if err := r.exchange(ctx, root, nil); err != nil {
					// A transient outage during Prepare can leave a pending grant
					// alongside a still-valid installation. Discard it only if the
					// server authenticates both original credentials for this target.
					if r.PendingToken == "" {
						return err
					}
					active, e := r.clientTLS()
					if e != nil || r.register(ctx, active) != nil {
						return err
					}
					r.Grant, r.PendingToken = "", ""
					if e := statefs.Write(root, filename, r, true); e != nil {
						return e
					}
				}
			}
			var err error
			cfg, err = r.clientTLS()
			if err != nil {
				return err
			}
			if time.Until(cfg.Certificates[0].Leaf.NotAfter) <= 10*24*time.Hour {
				if err = r.exchange(ctx, root, cfg); err != nil {
					retry = true
					log.Printf("device renewal deferred (%T)", err)
				} else {
					cfg, err = r.clientTLS()
					if err != nil {
						return err
					}
				}
			}
			s = *r
			return nil
		})
		if err == nil {
			err = s.register(ctx, cfg)
		}
		if err != nil {
			log.Printf("device setup: %v; retrying in %s", err, delay)
			select {
			case <-ctx.Done():
				return
			case <-time.After(delay):
			}
			delay = min(time.Minute, delay*2)
			continue
		}
		delay = time.Second
		until := time.Until(cfg.Certificates[0].Leaf.NotAfter) - 10*24*time.Hour
		if retry {
			until = 10 * time.Minute
		}
		session, stop := context.WithTimeout(ctx, until)
		serve(session, s.Token, cfg)
		stop()
	}
}
