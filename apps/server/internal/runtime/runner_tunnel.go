package runtime

import (
	"context"
	"crypto/ecdsa"
	"crypto/rand"
	"io"
	"net"
	"net/http"
	"net/url"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
)

func (h *handler) tunnelServerName() string {
	control, server, ok := h.runnerInstallURLs()
	if !ok || server != control+transport.DeviceTunnelPath {
		return ""
	}
	u, _ := url.Parse(h.deps.RunnerURL)
	return u.Hostname()
}

// Only the device currently bound to this node can open the relay. The nonce
// belongs to this socket and is discarded after the first response.
func (h *handler) admitTunnel(ctx context.Context, ws *websocket.Conn) bool {
	var challenge [32]byte
	rand.Read(challenge[:])
	ws.SetReadLimit(512)
	var p transport.TunnelProof
	if ws.Write(ctx, websocket.MessageBinary, challenge[:]) != nil || wsjson.Read(ctx, ws, &p) != nil || len(p.ID) == 0 || len(p.ID) > 128 {
		return false
	}
	var encoded string
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT device_certificate FROM runtime_nodes WHERE id=? AND status IN ('online','offline','draining') AND `+unmanagedDevice), p.ID).Scan(&encoded)
	if err != nil {
		return false
	}
	leaf := activeRunnerCertificate(encoded)
	now := time.Now()
	if leaf == nil || len(leaf.URIs) != 1 || leaf.URIs[0].String() != "spiffe://zakura/node/"+p.ID ||
		now.Before(leaf.NotBefore) || !now.Before(leaf.NotAfter) || leaf.CheckSignatureFrom(h.deps.DeviceIssuer.Authority()) != nil {
		return false
	}
	key, ok := leaf.PublicKey.(*ecdsa.PublicKey)
	digest := transport.TunnelDigest(p.ID, challenge[:])
	return ok && ecdsa.VerifyASN1(key, digest[:], p.Signature)
}

func (h *handler) deviceTunnel(w http.ResponseWriter, r *http.Request) {
	addr, ok := h.deps.RunnerListener.(*net.TCPAddr)
	if !ok || h.tunnelServerName() == "" || r.TLS == nil || len(r.TLS.VerifiedChains) != 0 ||
		r.URL.RawQuery != "" || len(r.Header.Values("Origin")) != 0 || len(r.Header.Values("Authorization")) != 0 {
		http.NotFound(w, r)
		return
	}
	// Bound pending handshakes independently of long-lived authenticated devices.
	if h.pendingTunnels.Add(1) > 128 {
		h.pendingTunnels.Add(-1)
		http.Error(w, "device handshake busy", http.StatusServiceUnavailable)
		return
	}
	ws, err := websocket.Accept(w, r, nil)
	if err != nil {
		h.pendingTunnels.Add(-1)
		return
	}
	defer ws.CloseNow()
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	admitted := h.admitTunnel(ctx, ws)
	h.pendingTunnels.Add(-1)
	if !admitted {
		return
	}
	// Only connect to our own bound listener. Neither the public Runner URL
	// nor any WebSocket header selects a dial target.
	target := *addr
	if target.IP.IsUnspecified() {
		target.IP = net.IPv4(127, 0, 0, 1)
	}
	inner, err := (&net.Dialer{}).DialContext(ctx, "tcp", target.String())
	if err != nil {
		return
	}
	cancel()
	defer inner.Close()
	outer := websocket.NetConn(h.deps.RunContext(), ws, websocket.MessageBinary)
	ws.SetReadLimit(128 << 10)
	done := make(chan struct{})
	go func() {
		_, _ = io.Copy(inner, outer)
		_ = inner.Close()
		_ = ws.CloseNow()
		close(done)
	}()
	_, _ = io.Copy(outer, inner)
	_ = ws.CloseNow()
	_ = inner.Close()
	<-done
}
