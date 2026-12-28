package dial

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/gorilla/websocket"

	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
	"github.com/Moonrend/Zakura/apps/agent/internal/sys"
)

type Config struct {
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
			log.Printf("zakura-agent: 连接断开: %v，%s 后重试", err, backoff)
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

func connectOnce(ctx context.Context, cfg Config) error {
	u, err := hubURL(cfg.ServerURL)
	if err != nil {
		return err
	}
	hdr := http.Header{}
	hdr.Set("Authorization", "Bearer "+cfg.Token)
	dialer := *websocket.DefaultDialer
	dialer.Proxy = sys.LoopbackAwareProxy
	c, _, err := dialer.DialContext(ctx, u, hdr)
	if err != nil {
		return err
	}
	defer c.Close()
	connCtx, cancel := context.WithCancel(ctx)
	defer cancel()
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
	if err := write(rpc.Hello(cfg.Token, sys.Version, cfg.Kind)); err != nil {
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
		_, data, err := c.ReadMessage()
		if err != nil {
			return err
		}
		var msg rpc.Msg
		if err := json.Unmarshal(data, &msg); err != nil {
			continue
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
	s := strings.TrimRight(strings.TrimSpace(server), "/")
	if s == "" {
		return "", os.ErrInvalid
	}
	u, err := url.Parse(s)
	if err != nil {
		return "", err
	}
	switch u.Scheme {
	case "http":
		u.Scheme = "ws"
	case "https":
		u.Scheme = "wss"
	case "ws", "wss":
	default:
		u.Scheme = "wss"
	}
	u.Path = strings.TrimRight(u.Path, "/") + "/api/runtime-nodes/hub"
	u.RawQuery = ""
	return u.String(), nil
}
