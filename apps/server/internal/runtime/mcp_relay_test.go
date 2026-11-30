// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

func TestIdleCatalogStreamDetectsChangesAndCloses(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	h.service = NewService(h.store)
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "Idle"})
	if err != nil {
		t.Fatal(err)
	}
	var revision atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"jsonrpc":"2.0","result":{"tools":[{"name":"tool_%d","inputSchema":{"type":"object"}}]}}`, revision.Load())
	}))
	defer up.Close()
	insertMCPInstance(t, d, "remote", "tenant", nil, "remote", "Remote", map[string]any{"url": up.URL})
	insertMCPBinding(t, d, "binding", "tenant", space.ID, "remote")
	p := httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: space.ID, APIKeyScopes: `["mcp"]`}
	sid := h.createSpaceMCPSession(mcpSessionOwner{TenantID: "tenant", SpaceID: space.ID}, false)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.watchMCPTools(w, r, p, space.ID, sid, 15*time.Millisecond)
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 4 * time.Second
	resp, err := client.Get(server.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	scan := bufio.NewScanner(resp.Body)
	id := ""
	for scan.Scan() {
		if next, ok := strings.CutPrefix(scan.Text(), "id: "); ok {
			if id != "" {
				if next == id {
					t.Fatal("duplicate revision")
				}
				h.deleteSpaceMCPSession(sid)
				for scan.Scan() {
				}
				if err := scan.Err(); err != nil {
					t.Fatal(err)
				}
				return
			}
			id = next
			duplicate, err := client.Get(server.URL)
			if err != nil {
				t.Fatal(err)
			}
			duplicate.Body.Close()
			if duplicate.StatusCode != 409 {
				t.Fatal("duplicate watcher accepted")
			}
			revision.Add(1)
		}
	}
	t.Fatalf("stream ended before changed revision: %v", scan.Err())
}

func TestMCPToolStreamRoundTrip(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d)}
	h.service = NewService(h.store)
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "Relay"})
	if err != nil {
		t.Fatal(err)
	}
	answers := make(chan mcpWireFrame, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req mcpWireFrame
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
			return
		}
		switch req.Method {
		case "tools/list":
			fmt.Fprintf(w, `{"jsonrpc":"2.0","id":%s,"result":{"tools":[{"name":"run","inputSchema":{"type":"object"}}]}}`, req.ID)
		case "tools/call":
			if !strings.Contains(string(req.Params), `"progressToken":"p1"`) {
				t.Error("missing progress token")
			}
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/progress\",\"params\":{\"progressToken\":\"p1\",\"progress\":1}}\n\ndata: {\"jsonrpc\":\"2.0\",\"method\":\"notifications/tools/list_changed\"}\n\ndata: {\"jsonrpc\":\"2.0\",\"id\":3,\"method\":\"elicitation/create\",\"params\":{\"message\":\"Proceed?\",\"requestedSchema\":{\"type\":\"object\"}}}\n\n")
			w.(http.Flusher).Flush()
			select {
			case a := <-answers:
				if string(a.ID) != "3" || string(a.Result) != `{"action":"decline"}` {
					t.Errorf("unexpected answer %s %s", a.ID, a.Result)
				}
			case <-r.Context().Done():
				return
			}
			fmt.Fprintf(w, "data: {\"jsonrpc\":\"2.0\",\"id\":%s,\"result\":{\"content\":[]}}\n\n", req.ID)
		case "":
			answers <- req
			w.WriteHeader(202)
		}
	}))
	defer upstream.Close()
	insertMCPInstance(t, d, "remote", "tenant", nil, "remote", "Remote", map[string]any{"url": upstream.URL})
	insertMCPBinding(t, d, "binding", "tenant", space.ID, "remote")
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := httpx.Principal{TenantID: "tenant", SpaceID: space.ID, APIKey: true, APIKeyID: r.Header.Get("X-Test-Key"), APIKeyScopes: `["mcp"]`}
		h.mcpServer(w, r.WithContext(httpx.WithPrincipal(r.Context(), p)))
	}))
	defer server.Close()
	client := server.Client()
	client.Timeout = 10 * time.Second
	sid := ""
	post := func(body, key string) *http.Response {
		t.Helper()
		req, err := http.NewRequest("POST", server.URL+"/mcp", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Mcp-Session-Id", sid)
		req.Header.Set("Accept", "application/json, text/event-stream")
		req.Header.Set("X-Test-Key", key)
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}
	init := post(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"capabilities":{"elicitation":{}}}}`, "owner")
	sid = init.Header.Get("Mcp-Session-Id")
	init.Body.Close()
	if sid == "" {
		t.Fatal("session missing")
	}
	stream := post(`{"jsonrpc":"2.0","id":2,"method":"tools/call","params":{"name":"mcp__remote__run","arguments":{},"_meta":{"progressToken":"p1"}}}`, "owner")
	defer stream.Body.Close()
	reader := gwNewSSEReader(stream.Body)
	for _, method := range []string{"notifications/progress", "notifications/tools/list_changed", "elicitation/create", ""} {
		ev, err := reader.Next()
		if err != nil {
			t.Fatal(err)
		}
		var frame mcpWireFrame
		if json.Unmarshal([]byte(ev.Data), &frame) != nil || frame.Method != method {
			t.Fatalf("unexpected frame %s", ev.Data)
		}
		switch method {
		case "elicitation/create":
			body := fmt.Sprintf(`{"jsonrpc":"2.0","id":%s,"result":{"action":"decline"}}`, frame.ID)
			for _, key := range []string{"other", "owner"} {
				resp := post(body, key)
				resp.Body.Close()
				if key == "other" && resp.StatusCode == 202 {
					t.Fatal("foreign answer accepted")
				}
				if key == "owner" {
					if resp.StatusCode != 202 {
						t.Fatalf("owner answer rejected: %d", resp.StatusCode)
					}
					replay := post(body, key)
					replay.Body.Close()
					if replay.StatusCode == 202 {
						t.Fatal("duplicate answer accepted")
					}
					break
				}
			}
		case "":
			if string(frame.ID) != "2" || string(frame.Result) != `{"content":[]}` {
				t.Fatalf("unexpected terminal frame %s", ev.Data)
			}
		}
	}
}
