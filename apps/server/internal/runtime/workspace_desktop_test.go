// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/coder/websocket"
	"github.com/go-chi/chi/v5"
)

func TestDesktopInputBatchesDuringAcknowledgement(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		server, client := net.Pipe()
		defer client.Close()
		ack := make(chan struct{})
		var batches [][]byte
		go forwardDesktopInput(t.Context(), server, func(ctx context.Context, data []byte) error {
			batches = append(batches, data)
			select {
			case <-ack:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
		first := []byte{5, 1, 0, 42, 0, 7}
		if _, err := client.Write(first); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		if len(batches) != 1 || !bytes.Equal(batches[0], first) {
			t.Fatal("first input was delayed")
		}
		var want []byte
		for i := range byte(20) {
			move := []byte{5, 1, 0, 43 + i, 0, 7}
			if _, err := client.Write(move); err != nil {
				t.Fatal(err)
			}
			want = append(want, move...)
		}
		synctest.Wait()
		ack <- struct{}{}
		synctest.Wait()
		if len(batches) != 2 || !bytes.Equal(batches[1], want) {
			t.Fatalf("ordered mouse burst = %v", batches)
		}
		// Disconnect with a write still outstanding. No retries or further RPCs.
		client.Close()
		synctest.Wait()
		if len(batches) != 2 {
			t.Fatal("replayed input on disconnect")
		}
	})
}

func TestDesktopSlowViewerOnlyRetiresOwnStream(t *testing.T) {
	s := &runnerSession{done: make(chan struct{})}
	defer s.close(context.Canceled)
	blocked, release, aborted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	defer close(release)
	detach := s.onStreamWithOverflow("screen", func(string, []byte) {
		close(blocked)
		<-release
	}, func() { close(aborted) })
	defer detach()
	s.queueStream("screen", "stdout", []byte("first"))
	<-blocked
	s.queueStream("screen", "stdout", make([]byte, runnerStreamMaxBytes-32))
	s.queueStream("screen", "stdout", []byte("overflow"))
	select {
	case <-aborted:
	case <-time.After(time.Second):
		t.Fatal("slow viewer was not disconnected")
	}
	s.queueStream("screen", "stdout", []byte("late"))
	s.queueStream("terminal", "stdout", []byte("ok"))
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.streamQueues["screen"] != nil || s.streamQueues["terminal"] == nil || s.streamBytes != s.streamQueues["terminal"].bytes {
		t.Fatalf("unexpected queues after overflow: %v, bytes=%d", s.streamQueues, s.streamBytes)
	}
}

func TestDesktopWebSocketTransport(t *testing.T) {
	const origin = "https://app.example"
	rig := newWorkspaceProxyRig(t)
	runner, err := rig.h.hub.get("node")
	if err != nil {
		t.Fatal(err)
	}
	defer runner.close(context.Canceled)
	defer rig.h.hub.remove(runner)
	attachProxyWorkspace(t, rig, "desktop-disk", "desktop-instance")
	token := rig.issue(t, "desktop")
	router := chi.NewRouter()
	router.Use(httpx.TransportBoundary(origin))
	router.Get("/api/spaces/{id}/desktop-proxy", rig.h.spaceDesktopProxy)
	server := httptest.NewServer(router)
	defer server.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	endpoint := "ws" + strings.TrimPrefix(server.URL, "http") + "/api/spaces/" + rig.space.ID + "/desktop-proxy?token=" + url.QueryEscape(token)
	dial := func(from string, want int) *websocket.Conn {
		t.Helper()
		ws, res, err := websocket.Dial(ctx, endpoint, &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {from}}})
		if res == nil || res.StatusCode != want || (err == nil) != (want == 101) {
			t.Fatalf("desktop upgrade: want %d, got %v, err=%v", want, res, err)
		}
		return ws
	}
	dial("https://other.example", http.StatusForbidden)
	ws := dial(origin, http.StatusSwitchingProtocols)
	defer ws.CloseNow()
	dial(origin, http.StatusUnauthorized)
	data := bytes.Repeat([]byte{0xff, 0, 7, 4, 5}, 4000)
	writer, err := ws.Writer(ctx, websocket.MessageBinary)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range [][]byte{data[:8000], data[8000:]} {
		if _, err := writer.Write(part); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var got []byte
	for len(got) < len(data) {
		kind, _, err := ws.Read(ctx)
		if err != nil || kind != websocket.MessageBinary {
			t.Fatalf("desktop output: %v, %v", kind, err)
		}
		rig.mu.Lock()
		got = got[:0]
		for _, call := range rig.calls {
			if call.method == "docker.exec.write" {
				raw, err := base64.StdEncoding.DecodeString(fmt.Sprint(call.params["base64"]))
				if err != nil || call.params["workspace"] == nil {
					t.Error("invalid or unbound desktop input")
				}
				got = append(got, raw...)
			}
		}
		rig.mu.Unlock()
	}
	if !bytes.Equal(got, data) {
		t.Fatal("fragmented desktop payload changed")
	}
	if err := rig.h.closeSpaceWorkspaceBridges(ctx, "tenant", rig.space.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(io.Discard, websocket.NetConn(ctx, ws, websocket.MessageBinary)); ctx.Err() != nil {
		t.Fatalf("revocation did not close viewer: %v", err)
	}
}
