package dial

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/internal/rpc"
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
