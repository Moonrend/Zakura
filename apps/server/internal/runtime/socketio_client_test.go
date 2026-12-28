// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

// After pnpm install, run ZAKURA_SOCKET_IO_CLIENT=1 go test ./internal/runtime -run TestSocketIOWebClient -v.
func TestSocketIOWebClient(t *testing.T) {
	if os.Getenv("ZAKURA_SOCKET_IO_CLIENT") != "1" {
		t.Skip("requires the Web workspace dependencies and two heartbeat cycles")
	}
	d := testDeps(t)
	d.DevHTTP = false
	token := seedProviderAdmin(t, d, "socket-web")
	pki := newNodePKI(t)
	r := chi.NewRouter()
	r.Use(httpx.TransportBoundary(socketWebOrigin), httpx.CORS(socketWebOrigin))
	RegisterRoutes(r, d)
	s := testTLSServer(t, http.HandlerFunc(func(w http.ResponseWriter, rq *http.Request) {
		if rq.TLS == nil || rq.Header.Get("Origin") == "" {
			http.Error(w, "missing TLS or web origin", 403)
			return
		}
		r.ServeHTTP(w, rq)
	}), pki.public)
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", filepath.Join("..", "..", "..", "web", "scripts", "test-socket-io.mjs"), s.URL, socketWebOrigin)
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "NODE_EXTRA_CA_CERTS=" + pki.trust}
	cmd.Stdin = strings.NewReader(token)
	out, err := cmd.CombinedOutput()
	t.Log(string(out))
	if err != nil {
		t.Fatal(err)
	}
}
