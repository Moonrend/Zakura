package dial

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"syscall"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/gorilla/websocket"
)

func TestHubURL(t *testing.T) {
	got, err := hubURL("https://zakura.example/app")
	if err != nil {
		t.Fatal(err)
	}
	if got != "wss://zakura.example/app/api/runtime-nodes/hub" {
		t.Fatalf("got %s", got)
	}
	t.Setenv("ZAKURA_DEV_HTTP", "")
	for _, raw := range []string{"http://127.0.0.1", "ws://localhost", "ftp://server", "https://u:p@example", "wss://example/?token=x", "https://foo/#x"} {
		if _, err := hubURL(raw); err == nil {
			t.Fatal("accepted unsafe hub URL")
		}
	}
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	for _, raw := range []string{"ws://runner", "http://10.0.0.1", "http://localhost.evil"} {
		if _, err := hubURL(raw); err == nil {
			t.Fatal("non-local dev exception")
		}
	}
	got, err = hubURL("http://127.0.0.1:8787")
	if err != nil {
		t.Fatal(err)
	}
	if got != "ws://127.0.0.1:8787/api/runtime-nodes/hub" {
		t.Fatalf("got %s", got)
	}
}

func TestConcurrentRPCAndHeartbeatWritesAndCancellation(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	verified := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			verified <- err
			return
		}
		defer ws.Close()
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		var hello rpc.Msg
		if err := ws.ReadJSON(&hello); err != nil {
			verified <- err
			return
		}
		if r.Header.Get("Authorization") != "Bearer test" || r.URL.RawQuery != "" || hello.Type != "hello" || bytes.Contains(hello.Params, []byte("token")) {
			verified <- fmt.Errorf("invalid handshake or repeated credential")
			return
		}
		const count = 200
		for i := 0; i < count; i++ {
			if err := ws.WriteJSON(rpc.Msg{Type: "req", ID: fmt.Sprint(i), Method: "test.unknown"}); err != nil {
				verified <- err
				return
			}
			if err := ws.WriteJSON(rpc.Msg{Type: "ping", ID: fmt.Sprint(i)}); err != nil {
				verified <- err
				return
			}
		}
		replies, pongs := 0, 0
		for replies+pongs < count*2 {
			var msg rpc.Msg
			if err := ws.ReadJSON(&msg); err != nil {
				verified <- err
				return
			}
			switch msg.Type {
			case "res":
				replies++
			case "pong":
				pongs++
			}
		}
		if replies != count || pongs != count {
			verified <- fmt.Errorf("replies=%d pongs=%d", replies, pongs)
			return
		}
		verified <- nil
		// Keep the socket idle until cancellation closes the agent's read loop.
		_, _, _ = ws.ReadMessage()
	}))
	defer server.Close()
	done := make(chan error, 1)
	var beats int
	var connected bool
	go func() {
		done <- connectOnce(ctx, Config{ServerURL: server.URL, Token: "test", Kind: "server", Handler: rpc.New("server", t.TempDir()), Heartbeat: func(live bool) {
			connected = live
			if live {
				beats++
			}
		}})
	}()
	select {
	case err := <-verified:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("concurrent replies stalled")
	}
	cancel()
	select {
	case <-done:
		if connected || beats != 200 {
			t.Fatalf("connected=%v beats=%d after cancellation", connected, beats)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("cancellation did not close the idle connection")
	}
}

func TestSilentHubEndsConnection(t *testing.T) {
	t.Setenv("ZAKURA_DEV_HTTP", "1")
	defer func(previous time.Duration) { idleTimeout = previous }(idleTimeout)
	idleTimeout = 400 * time.Millisecond
	pinged := make(chan error, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := (&websocket.Upgrader{}).Upgrade(w, r, nil)
		if err != nil {
			pinged <- err
			return
		}
		defer ws.Close()
		var hello rpc.Msg
		if err := ws.ReadJSON(&hello); err != nil {
			pinged <- err
			return
		}
		// Regular pings keep the connection open well past the idle timeout.
		for i := 0; i < 8; i++ {
			time.Sleep(100 * time.Millisecond)
			var pong rpc.Msg
			if err := ws.WriteJSON(rpc.Msg{Type: "ping", ID: fmt.Sprint(i)}); err != nil {
				pinged <- err
				return
			}
			if err := ws.ReadJSON(&pong); err != nil || pong.Type != "pong" {
				pinged <- fmt.Errorf("ping %d: %v", i, err)
				return
			}
		}
		pinged <- nil
		// Then fall silent without closing, like a path lost behind a proxy.
		_, _, _ = ws.ReadMessage()
	}))
	defer server.Close()
	started := time.Now()
	done := make(chan error, 1)
	go func() {
		done <- connectOnce(context.Background(), Config{ServerURL: server.URL, Token: "test", Kind: "server", Handler: rpc.New("server", t.TempDir())})
	}()
	select {
	case err := <-done:
		if e := <-pinged; e != nil {
			t.Fatal(e)
		}
		if !errors.Is(err, errIdle) || time.Since(started) < 2*idleTimeout {
			t.Fatalf("got %v after %s", err, time.Since(started))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("silent hub kept the connection open")
	}
}

func TestDisconnectReasonOmitsLibraryText(t *testing.T) {
	refused := &net.OpError{Op: "dial", Net: "tcp", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("relay: %w", errIdle), idleTimeout.String() + " 内未收到服务端消息"},
		{transport.UpgradeRefused(502), "握手被拒绝 HTTP 502"},
		{fmt.Errorf("failed to WebSocket dial: %w", refused), syscall.ECONNREFUSED.Error()},
		{&url.Error{Op: "Get", URL: "https://example.test/?ticket=not-for-logs", Err: io.EOF}, "连接被关闭"},
		{&websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "not-for-logs"}, "服务端关闭连接 1008"},
		{errors.New("not-for-logs"), "*errors.errorString"},
	} {
		if got := disconnectReason(c.err); got != c.want {
			t.Errorf("%T: got %q, want %q", c.err, got, c.want)
		}
	}
}
