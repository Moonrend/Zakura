package device

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

// TunnelDialer replaces only TCP. The calling HTTP or Hub client still performs
// its normal mTLS handshake before sending the runtime bearer. The outer WSS
// handshake uses system trust, no device certificate and no credentials.
func TunnelDialer(endpoint string, cfg *tls.Config) func(context.Context, string, string) (net.Conn, error) {
	return func(ctx context.Context, _, _ string) (net.Conn, error) {
		if !strings.HasPrefix(endpoint, "https://") || cfg == nil || cfg.ServerName == "" || len(cfg.Certificates) != 1 {
			return nil, errors.New("invalid device tunnel settings")
		}
		pair := cfg.Certificates[0]
		key, ok := pair.PrivateKey.(*ecdsa.PrivateKey)
		if !ok || pair.Leaf == nil || len(pair.Leaf.URIs) != 1 {
			return nil, errors.New("missing device key")
		}
		id := strings.TrimPrefix(pair.Leaf.URIs[0].String(), "spiffe://zakura/node/")
		if !validID.MatchString(id) {
			return nil, errors.New("invalid device identity")
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		client := &http.Client{Transport: &http.Transport{Proxy: sys.LoopbackAwareProxy}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		ws, resp, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPClient: client})
		if errors.Is(err, websocket.ErrBadStatus) && resp != nil {
			return nil, transport.UpgradeRefused(resp.StatusCode)
		}
		if err != nil {
			return nil, err
		}
		ws.SetReadLimit(32)
		kind, challenge, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageBinary || len(challenge) != 32 {
			ws.CloseNow()
			return nil, errors.New("invalid device tunnel challenge")
		}
		digest := transport.TunnelDigest(id, challenge)
		sig, err := ecdsa.SignASN1(rand.Reader, key, digest[:])
		if err != nil || wsjson.Write(ctx, ws, transport.TunnelProof{ID: id, Signature: sig}) != nil {
			ws.CloseNow()
			return nil, errors.New("device tunnel proof failed")
		}
		// The dial context ends as soon as the transport acquires the socket.
		// The owner controls its lifetime through Close and deadlines.
		conn := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
		ws.SetReadLimit(128 << 10)
		return conn, nil
	}
}
