// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Unwrap lets ResponseController reach Flush through this status tracker and
// through any middleware wrappers below it.
type gatewayResponseWriter struct {
	http.ResponseWriter
	committed atomic.Bool
	streaming atomic.Bool
}

func (w *gatewayResponseWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func (w *gatewayResponseWriter) WriteHeader(status int) {
	w.streaming.Store(isEventStream(w.Header().Get("Content-Type")))
	w.committed.Store(true)
	w.ResponseWriter.WriteHeader(status)
}
func (w *gatewayResponseWriter) Write(p []byte) (int, error) {
	if !w.committed.Load() {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(p)
}

// Keep the buffered reader for replay: it may already contain subsequent events.
func readStreamCommit(body *bufio.Reader) ([]byte, error) {
	var out bytes.Buffer
	lineStart := 0
	sawData := false
	for out.Len() < 64<<10 {
		line, err := body.ReadSlice('\n')
		if out.Len()+len(line) > 64<<10 {
			return nil, errors.New("first stream event exceeds 64 KiB")
		}
		out.Write(line)
		if err == nil {
			field := bytes.TrimRight(out.Bytes()[lineStart:], "\r\n")
			if len(field) == 0 {
				if sawData && !gatewayHeartbeat(out.Bytes()) {
					return out.Bytes(), nil
				}
				// Comments and pings may continue after a broken upstream.
				// They must not commit a route or mask its first error.
				out.Reset()
				sawData = false
			} else if data, ok := bytes.CutPrefix(field, []byte("data:")); ok && len(bytes.TrimSpace(data)) > 0 {
				sawData = true
			}
			lineStart = out.Len()
		}
		if err != nil && err != bufio.ErrBufferFull {
			return nil, fmt.Errorf("stream failed before first complete event: %w", err)
		}
	}
	return nil, errors.New("first stream event exceeds 64 KiB")
}

func gatewayHeartbeat(frame []byte) bool {
	var hasData bool
	for line := range bytes.SplitSeq(frame, []byte("\n")) {
		if value, ok := bytes.CutPrefix(line, []byte("event:")); ok {
			switch string(bytes.TrimSpace(value)) {
			case "ping", "heartbeat", "keepalive":
				return true
			}
		}
		if value, ok := bytes.CutPrefix(line, []byte("data:")); ok {
			value = bytes.TrimSpace(value)
			if len(value) == 0 {
				continue
			}
			hasData = true
			if len(value) <= 1024 && (bytes.Contains(value, []byte("ping")) || bytes.Contains(value, []byte("heartbeat")) || bytes.Contains(value, []byte("keepalive"))) {
				var event struct {
					Type string `json:"type"`
				}
				if json.Unmarshal(value, &event) != nil {
					event.Type = string(value)
				}
				switch event.Type {
				case "ping", "heartbeat", "keepalive":
					return true
				}
			}
		}
	}
	return !hasData
}

var errGatewayNoProgress = errors.New("model provider stream timed out waiting for data")

// The request context governs both headers and body. Reset only on complete
// provider events, even if a comment or ping spans several network reads.
type gatewayProgressBody struct {
	io.ReadCloser
	ctx       context.Context
	timer     *time.Timer
	cancel    context.CancelFunc
	idle      time.Duration
	sse       bool
	frame     []byte
	oversize  bool
	lineBytes int
}

func (b *gatewayProgressBody) Close() error {
	b.timer.Stop()
	b.cancel()
	return b.ReadCloser.Close()
}

func (b *gatewayProgressBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil && errors.Is(context.Cause(b.ctx), errGatewayNoProgress) {
		err = errGatewayNoProgress
	}
	if !b.sse {
		return n, err
	}
	progress := false
	for _, c := range p[:n] {
		if len(b.frame) < 4096 {
			b.frame = append(b.frame, c)
		} else {
			b.oversize = true
		}
		if c != '\n' {
			if c != '\r' {
				b.lineBytes++
			}
			continue
		}
		if b.lineBytes == 0 {
			if bytes.HasPrefix(b.frame, []byte("data:")) || bytes.Contains(b.frame, []byte("\ndata:")) {
				if b.oversize || !gatewayHeartbeat(b.frame) {
					progress = true
				}
			}
			b.frame = b.frame[:0]
			b.oversize = false
		}
		b.lineBytes = 0
	}
	if progress {
		b.timer.Reset(b.idle)
	}
	return n, err
}

var gatewayStreamBuffers = sync.Pool{New: func() any {
	buffer := make([]byte, 32<<10)
	return &buffer
}}

// A stream is bounded in working memory, not total lifetime bytes. Flush after
// each upstream read so a persistent SSE connection delivers tokens promptly.
func copyProviderStream(w http.ResponseWriter, body io.Reader) error {
	buffer := gatewayStreamBuffers.Get().(*[]byte)
	defer gatewayStreamBuffers.Put(buffer)
	controller := http.NewResponseController(w)
	for {
		n, readErr := body.Read(*buffer)
		if n > 0 {
			written, err := w.Write((*buffer)[:n])
			if err != nil {
				return err
			}
			if written != n {
				return io.ErrShortWrite
			}
			if err := controller.Flush(); err != nil && !errors.Is(err, http.ErrNotSupported) {
				return err
			}
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return nil
			}
			return readErr
		}
	}
}

// Preserve structured upstream diagnostics without letting a silent error body
// block failover. Closing a net/http response body interrupts its pending read.
func readGatewayErrorBody(ctx context.Context, body io.ReadCloser) []byte {
	done := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(io.LimitReader(body, maxProviderErrorResponse))
		done <- data
	}()
	timer := time.NewTimer(100 * time.Millisecond)
	defer timer.Stop()
	select {
	case data := <-done:
		return data
	case <-ctx.Done():
	case <-timer.C:
	}
	_ = body.Close()
	return <-done
}
