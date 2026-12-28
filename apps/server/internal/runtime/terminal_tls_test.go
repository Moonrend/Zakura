package runtime

import (
	"bufio"
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/agent/transport"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// Use a real issued ticket and WSS connection, with the fixture Runner providing
// the PTY. Rejected origins and paths must not consume the intended upgrade.
func TestTerminalTicketOverWSS(t *testing.T) {
	const origin = "https://app.example"
	rig, _, token, _, _ := attachedTerminalFixture(t, false)
	router := chi.NewRouter()
	router.Use(httpx.TransportBoundary(origin))
	router.Get("/api/spaces/{id}/computers/{cid}/terminal-proxy", rig.h.computerTerminalProxy)
	pki := newNodePKI(t)
	server := testTLSServer(t, router, pki.public)
	roots, err := transport.Roots(pki.trust)
	if err != nil {
		t.Fatal(err)
	}
	addr := server.Listener.Addr().String()
	upgrade := func(from, computer string, want int) {
		t.Helper()
		dialer := tls.Dialer{Config: &tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13}}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()
		conn, err := dialer.DialContext(ctx, "tcp", addr)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { conn.Close() })
		conn.SetDeadline(time.Now().Add(5 * time.Second))
		path := fmt.Sprintf("/api/spaces/%s/computers/%s/terminal-proxy?token=%s", rig.space.ID, computer, url.QueryEscape(token))
		if _, err = fmt.Fprintf(conn, "GET %s HTTP/1.1\r\nHost: %s\r\nOrigin: %s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", path, addr, from); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(conn)
		res, err := http.ReadResponse(r, &http.Request{Method: http.MethodGet})
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if res.StatusCode != want {
			t.Fatalf("terminal upgrade returned %d, want %d", res.StatusCode, want)
		}
		if want == http.StatusSwitchingProtocols {
			if frame, err := readRunnerServerText(r); err != nil || !strings.Contains(frame, `"type":"ready"`) {
				t.Fatalf("terminal did not become ready: %v", err)
			}
		}
	}
	upgrade("https://other.example", "attached", http.StatusForbidden)
	upgrade(origin, "another", http.StatusUnauthorized)
	upgrade(origin, "attached", http.StatusSwitchingProtocols)
	upgrade(origin, "attached", http.StatusUnauthorized)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	if err := rig.h.closeOwnerWorkspaceBridges(ctx, "tenant", rig.space.ID, "attached"); err != nil {
		t.Fatal(err)
	}
}
