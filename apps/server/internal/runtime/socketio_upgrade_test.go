// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

const socketWebOrigin = "https://localhost:25301"

func socketUpgradeFixture(t *testing.T) (string, string) {
	t.Helper()
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	r := chi.NewRouter()
	r.Use(httpx.TransportBoundary(socketWebOrigin, "https://localhost:25787"), httpx.CORS(socketWebOrigin))
	RegisterRoutes(r, d)
	s := httptest.NewServer(r)
	t.Cleanup(s.Close)
	return s.URL, token
}

func openProbe(t *testing.T, base, query, origin string, want int) (net.Conn, *bufio.Reader) {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.DialTimeout("tcp", u.Host, 3*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	conn.SetDeadline(time.Now().Add(4 * time.Second))
	req, err := http.NewRequest("GET", base+"/api/socket.io?EIO=4&transport=websocket"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Connection", "Upgrade")
	req.Header.Set("Upgrade", "websocket")
	req.Header.Set("Sec-WebSocket-Version", "13")
	req.Header.Set("Sec-WebSocket-Key", "dGhlIHNhbXBsZSBub25jZQ==")
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	if err := req.Write(conn); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(conn)
	resp, err := http.ReadResponse(r, req)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != want {
		t.Fatalf("upgrade status %d, want %d", resp.StatusCode, want)
	}
	if want != 101 {
		resp.Body.Close()
		conn.Close()
	}
	return conn, r
}

func TestSocketIOUpgradeRetainsSession(t *testing.T) {
	base, token := socketUpgradeFixture(t)
	sid, poll := engineOpen(t, base)
	enginePost(t, poll, `40{"token":"`+token+`"}`)
	if !strings.Contains(enginePoll(t, poll), `40{"sid":"`+sid+`"}`) {
		t.Fatal("polling auth failed")
	}
	enginePost(t, poll, `421["sync:unsub",{}]`)
	if got := enginePoll(t, poll); got != `431[{"ok":true}]` {
		t.Fatal(got)
	}
	conn, r := openProbe(t, base, "&sid="+sid, socketWebOrigin, 101)
	writeMaskedText(t, conn, "2probe")
	if got := readServerText(t, r); got != "3probe" {
		t.Fatalf("wanted 3probe, received %q", got)
	}
	if got := enginePoll(t, poll); got != "6" {
		t.Fatalf("outstanding poll received %q", got)
	}
	enginePost(t, poll, `422["sync:unsub",{}]`)
	writeMaskedText(t, conn, "5")
	writeMaskedText(t, conn, `423["sync:unsub",{}]`)
	for _, want := range []string{`432[{"ok":true}]`, `433[{"ok":true}]`} {
		if got := readServerText(t, r); got != want {
			t.Fatalf("wanted %q, got %q", want, got)
		}
	}
	openProbe(t, base, "&sid="+sid, socketWebOrigin, 400)
	for _, method := range []string{"GET", "POST", "DELETE"} {
		req, _ := http.NewRequest(method, poll, nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != 400 {
			t.Fatalf("stale polling %s: %d", method, resp.StatusCode)
		}
	}
	writeMaskedText(t, conn, "2")
	if got := readServerText(t, r); got != "3" {
		t.Fatal(got)
	}
}

func TestSocketIOUpgradeRejectsInvalidSIDAndPreservesPolling(t *testing.T) {
	base, token := socketUpgradeFixture(t)
	sid, poll := engineOpen(t, base)
	for _, query := range []string{"&sid=", "&sid=unknown", "&sid=" + sid + "&sid=" + sid, "&sid=" + sid + "&token=x"} {
		openProbe(t, base, query, socketWebOrigin, 400)
	}
	for _, origin := range []string{"", "https://untrusted.invalid"} {
		openProbe(t, base, "&sid="+sid, origin, 403)
	}
	conn, r := openProbe(t, base, "&sid="+sid, socketWebOrigin, 101)
	openProbe(t, base, "&sid="+sid, socketWebOrigin, 400)
	writeMaskedText(t, conn, "2probe")
	if got := readServerText(t, r); got != "3probe" {
		t.Fatal(got)
	}
	writeMaskedText(t, conn, `40{"token":"`+token+`"}`)
	if _, err := r.ReadByte(); err != io.EOF {
		t.Fatalf("expected probe to close, got %v", err)
	}
	enginePost(t, poll, `421["sync:unsub",{}]`+"\x1e2")
	if got := enginePoll(t, poll); got != "3" {
		t.Fatalf("failed probe changed session: %q", got)
	}
	enginePost(t, poll, fmt.Sprintf(`40{"token":%q}`, token))
	if !strings.Contains(enginePoll(t, poll), "presence:state") {
		t.Fatal("fallback login failed")
	}
	enginePost(t, poll, "41")
	openProbe(t, base, "&sid="+sid, socketWebOrigin, 400)
}
