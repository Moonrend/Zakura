package dial

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Moonrend/Zakura/apps/agent/internal/device"
	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
	"github.com/Moonrend/Zakura/apps/agent/transport"
)

// The control plane pings every 20 seconds. A proxy, TUN device or NAT can
// keep a dead path open indefinitely, so a silent hub ends the connection.
var idleTimeout = 45 * time.Second

var errIdle = errors.New("hub idle timeout")

type Config struct {
	DeviceTLS *tls.Config
	ServerURL string
	Token     string
	Kind      string
	Handler   *rpc.Handler
	Heartbeat func(connected bool)
}

func Loop(ctx context.Context, cfg Config) {
	backoff := time.Second
	for {
		if ctx.Err() != nil {
			return
		}
		started := time.Now()
		err := connectOnce(ctx, cfg)
		if time.Since(started) > 5*time.Second {
			backoff = time.Second
		}
		if err != nil {
			log.Printf("zakura-agent: 连接断开 (%s)，%s 后重试", disconnectReason(err), backoff)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(backoff):
		}
		if backoff < 30*time.Second {
			backoff *= 2
		}
	}
}

// Library errors can embed request URLs, so log only the failure class.
func disconnectReason(err error) string {
	var refused transport.UpgradeRefused
	var errno syscall.Errno
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var op *net.OpError
	var netErr net.Error
	var closed *websocket.CloseError
	switch {
	case errors.Is(err, errIdle):
		return fmt.Sprintf("%s 内未收到服务端消息", idleTimeout)
	case errors.As(err, &refused):
		return fmt.Sprintf("握手被拒绝 HTTP %d", int(refused))
	case errors.As(err, &errno):
		return errno.Error()
	case errors.As(err, &dns):
		return "DNS 解析失败"
	case errors.As(err, &cert):
		return "服务端证书校验失败"
	case errors.As(err, &op) && op.Op == "remote error" && op.Err != nil:
		return op.Err.Error() // a TLS alert from the peer
	case errors.As(err, &netErr) && netErr.Timeout():
		return "超时"
	case errors.As(err, &closed) && closed.Code != websocket.CloseAbnormalClosure:
		return fmt.Sprintf("服务端关闭连接 %d", closed.Code)
	case errors.As(err, &closed), errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
		return "连接被关闭"
	}
	return fmt.Sprintf("%T", err)
}

func connectOnce(ctx context.Context, cfg Config) error {
	base, tunnel := strings.CutSuffix(cfg.ServerURL, transport.DeviceTunnelPath)
	u, err := hubURL(base)
	if err != nil {
		return err
	}
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+cfg.Token)
	dialer := *websocket.DefaultDialer
	dialer.Proxy = sys.LoopbackAwareProxy
	dialer.TLSClientConfig = cfg.DeviceTLS
	if tunnel {
		dialer.Proxy = nil
		dialer.NetDialContext = device.TunnelDialer(cfg.ServerURL, cfg.DeviceTLS)
	} else if cfg.DeviceTLS == nil {
		dialer.TLSClientConfig, err = transport.ClientTLS(true)
		if err != nil {
			return err
		}
	}
	c, resp, err := dialer.DialContext(ctx, u, hdr)
	if errors.Is(err, websocket.ErrBadHandshake) && resp != nil {
		return transport.UpgradeRefused(resp.StatusCode)
	}
	if err != nil {
		return err
	}
	defer c.Close()
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	if tc, ok := c.UnderlyingConn().(*tls.Conn); ok {
		// A continuously busy socket must not outlive its verified peer chain.
		chain := tc.ConnectionState().VerifiedChains[0]
		end := chain[0].NotAfter
		for _, cert := range chain {
			if cert.NotAfter.Before(end) {
				end = cert.NotAfter
			}
		}
		expiry := time.AfterFunc(time.Until(end), cancel)
		defer expiry.Stop()
	}
	stopClose := context.AfterFunc(connCtx, func() { _ = c.Close() })
	defer stopClose()

	// RPC、流和心跳来自不同 goroutine；Gorilla 只允许一个并发 writer。
	var writeMu sync.Mutex
	write := func(m rpc.Msg) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return c.WriteJSON(m)
	}
	if err := write(rpc.Hello(sys.Version, cfg.Kind)); err != nil {
		return err
	}

	send := func(m rpc.Msg) {
		if connCtx.Err() != nil {
			return
		}
		if err := write(m); err != nil {
			cancel()
		}
	}

	if menu := cfg.Handler.Menu; menu != nil {
		menu.SetRequest(func() { send(rpc.Msg{Type: "update.request"}) })
		defer menu.SetRequest(nil)
	}
	var requestMu sync.Mutex
	requests := map[string]context.CancelFunc{}
	var workers sync.WaitGroup
	defer func() {
		if cfg.Heartbeat != nil {
			cfg.Heartbeat(false)
		}
		cancel()
		// Release blocked writes before waiting. Sweep again for late registrations.
		cfg.Handler.CloseStreams()
		workers.Wait()
		cfg.Handler.CloseStreams()
		cfg.Handler.CloseACPShells()
	}()
	c.SetReadLimit(16 << 20)
	for {
		deadline := time.Now().Add(idleTimeout)
		_ = c.SetReadDeadline(deadline)
		_, data, err := c.ReadMessage()
		if err != nil {
			// Through the tunnel, an expired deadline surfaces as a canceled
			// relay read rather than a timeout error.
			if !time.Now().Before(deadline) {
				return errIdle
			}
			return err
		}
		var msg rpc.Msg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
		}
		if cfg.Handler.Menu != nil && (msg.Type == "runner.settings" || msg.Type == "update.status" || msg.Type == "welcome" || msg.Type == "ping") {
			cfg.Handler.Menu.Receive(msg.Type, msg.ID, msg.Params)
		}
		if msg.Type == "welcome" || msg.Type == "ping" {
			if cfg.Heartbeat != nil {
				cfg.Heartbeat(true)
			}
			if msg.Type == "ping" {
				send(rpc.Msg{Type: "pong", ID: msg.ID})
			}
			continue
		}
		if msg.Type == "cancel" {
			requestMu.Lock()
			stop := requests[msg.ID]
			requestMu.Unlock()
			if stop != nil {
				stop()
			}
			continue
		}
		if msg.Type != "req" {
			continue
		}
		requestCtx, stop := context.WithCancel(connCtx)
		requestMu.Lock()
		if requests[msg.ID] != nil {
			requestMu.Unlock()
			stop()
			continue
		}
		requests[msg.ID] = stop
		requestMu.Unlock()
		workers.Add(1)
		go func(msg rpc.Msg) {
			defer workers.Done()
			defer stop()
			defer func() { requestMu.Lock(); delete(requests, msg.ID); requestMu.Unlock() }()
			reply := send
			if msg.TimeDevice {
				start := time.Now()
				reply = func(out rpc.Msg) {
					if out.Type == "res" {
						out.DeviceMicros = max(1, time.Since(start).Microseconds())
					}
					send(out)
				}
			}
			cfg.Handler.Dispatch(requestCtx, msg, reply)
		}(msg)
	}
}

func hubURL(server string) (string, error) {
	base := strings.TrimSpace(server)
	if strings.HasPrefix(base, "wss://") {
		base = "https://" + strings.TrimPrefix(base, "wss://")
	}
	if strings.HasPrefix(base, "ws://") {
		base = "http://" + strings.TrimPrefix(base, "ws://")
	}
	u, err := transport.BaseURL(base)
	if err != nil {
		return "", err
	}
	if u.Scheme == "http" {
		u.Scheme = "ws"
	} else {
		u.Scheme = "wss"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/runtime-nodes/hub"
	return u.String(), nil
}

// Reject invalid startup settings rather than retrying a downgrade indefinitely.
func Validate(server string) error {
	if _, err := hubURL(server); err != nil {
		return err
	}
	if _, err := transport.ClientTLS(true); err != nil {
		return errors.New("invalid agent TLS credentials or trust bundle")
	}
	return nil
}
