// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"crypto/sha1"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func (h *handler) socketWebsocket(w http.ResponseWriter, r *http.Request) {
	if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
		httpx.Error(w, 426, "websocket upgrade required")
		return
	}
	key := r.Header.Get("Sec-WebSocket-Key")
	decoded, err := base64.StdEncoding.DecodeString(key)
	hijacker, ok := w.(http.Hijacker)
	if !ok || r.Method != http.MethodGet || err != nil || len(decoded) != 16 || r.Header.Get("Sec-WebSocket-Version") != "13" {
		httpx.Error(w, 400, "invalid websocket handshake")
		return
	}
	sid := r.URL.Query().Get("sid")
	origin := r.Header.Get("Origin")
	var c *realtimeClient
	if sid != "" {
		c = h.pollingSession(sid, origin, true)
		if c == nil {
			httpx.Error(w, 400, "unknown sid")
			return
		}
		// The tentative socket owns no session state until the client sends 5.
		defer func() {
			c.mu.Lock()
			c.probing, c.probeReady = false, false
			c.mu.Unlock()
		}()
	} else {
		c = h.newRealtimeClient(false)
		defer c.close()
		if !registerRealtimeClient(c) {
			httpx.Error(w, http.StatusServiceUnavailable, "too many realtime connections")
			return
		}
	}
	conn, rw, err := hijacker.Hijack()
	if err != nil {
		return
	}
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(10 * time.Second))
	sum := sha1.Sum([]byte(key + wsGUID))
	accept := base64.StdEncoding.EncodeToString(sum[:])
	_, _ = rw.WriteString("HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\nSec-WebSocket-Accept: " + accept + "\r\n\r\n")
	if rw.Flush() != nil {
		return
	}
	if sid != "" {
		if !c.probeWebsocket(rw, origin) {
			return
		}
		defer c.close()
	} else {
		_ = c.send(fmt.Sprintf(`0{"sid":%q,"upgrades":[],"pingInterval":25000,"pingTimeout":20000,"maxPayload":2000000}`, c.id))
	}
	_ = conn.SetDeadline(time.Time{})
	c.mu.Lock()
	c.onClose = func() { _ = conn.Close() }
	c.mu.Unlock()
	// Keep one writer for application packets, heartbeats and control frames.
	pongs := make(chan []byte, 1)
	go c.writeSocket(conn, rw.Writer, pongs)
	for {
		opcode, payload, err := readWSFrame(rw.Reader)
		if err != nil || opcode == 8 {
			return
		}
		switch opcode {
		case 9:
			select {
			case pongs <- payload:
			case <-c.done:
				return
			}
		case 1:
			_ = c.handlePacket(r.Context(), string(payload))
		}
	}
}

func (c *realtimeClient) probeWebsocket(rw *bufio.ReadWriter, origin string) bool {
	read := func(want string) bool {
		final, op, data, err := readWSFrameParts(rw.Reader, 6)
		return err == nil && final && op == 1 && string(data) == want
	}
	if !read("2probe") || writeWSFrame(rw.Writer, 1, []byte("3probe")) != nil {
		return false
	}
	c.mu.Lock()
	c.probeReady = true
	c.notifyWriterLocked()
	c.mu.Unlock()
	if !read("5") {
		return false
	}
	c.inputMu.Lock()
	defer c.inputMu.Unlock()
	c.mu.Lock()
	defer c.mu.Unlock()
	select {
	case <-c.done:
		return false
	default:
	}
	if !c.polling || c.origin != "" && c.origin != origin {
		return false
	}
	c.polling, c.probing, c.probeReady = false, false, false
	// Wake every outstanding GET without letting one steal a future WS wake.
	close(c.wake)
	c.wake = make(chan struct{}, 1)
	return true
}

// Both transports consume the same queue. The first drain includes everything
// enqueued after the last polling response, even when its wake was consumed.
func (c *realtimeClient) writeSocket(conn net.Conn, w *bufio.Writer, pongs <-chan []byte) {
	defer conn.Close()
	write := func(op byte, payload []byte) error {
		_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
		return writeWSFrame(w, op, payload)
	}
	for {
		c.mu.Lock()
		packets := c.queue
		c.queue = nil
		c.mu.Unlock()
		for _, packet := range packets {
			if write(1, []byte(packet)) != nil {
				return
			}
		}
		select {
		case <-c.done:
			return
		case <-c.wake:
		case payload := <-pongs:
			if write(10, payload) != nil {
				return
			}
		}
	}
}
