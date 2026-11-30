package runtime

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

func TestWorkspacePreflightFailureDoesNotRetainLease(t *testing.T) {
	for _, scenario := range []string{"start-list", "stop-list", "mkdir", "empty-path", "pull", "unsupported-receipts"} {
		t.Run(scenario, func(t *testing.T) {
			d := testDeps(t)
			seedTenant(t, d, "tenant")
			node := "node"
			space, err := NewStore(d).CreateSpace(context.Background(), "tenant", Space{Name: scenario, RuntimeNodeID: &node, WorkspaceKind: "container", WorkspaceStatus: "stopped"})
			if err != nil {
				t.Fatal(err)
			}
			h := builtinToolHarness(t, d, "rnr_preflight_"+scenario, func(method string, params map[string]any) (any, error) {
				switch method {
				case "sys.info":
					return map[string]any{"kind": "server", "storageRoot": "/srv/zakura"}, nil
				case "docker.list":
					if strings.HasSuffix(scenario, "-list") {
						return nil, errors.New("fixture inspect failed")
					}
					return []computerContainer{}, nil
				case "host.fs.mkdir":
					if scenario == "mkdir" {
						return nil, errors.New("fixture mkdir failed")
					}
					if scenario == "empty-path" {
						return map[string]any{"abs": ""}, nil
					}
					return map[string]any{"abs": "/srv/zakura/workspace"}, nil
				case "docker.images":
					return []computerImageStatus{}, nil
				case "docker.pull":
					if scenario == "pull" {
						return nil, errors.New("fixture registry unavailable")
					}
					return map[string]any{}, nil
				default:
					return nil, fmt.Errorf("must not mutate container: %s", method)
				}
			})
			for attempt := 0; attempt < 2; attempt++ {
				if scenario == "stop-list" {
					err = h.stopSpaceWorkspace(context.Background(), space)
				} else {
					err = h.startSpaceWorkspace(context.Background(), space)
				}
				if err == nil || errors.Is(err, errWorkspaceStarting) {
					t.Fatalf("attempt %d did not return retryable preflight failure: %v", attempt, err)
				}
				failure := err.Error()
				var leases int64
				if err := d.Gorm.Table("computer_workspace_leases").Where("space_id=?", space.ID).Count(&leases).Error; err != nil || leases != 0 {
					t.Fatalf("preflight retained lease: %d %v", leases, err)
				}
				current, err := h.store.GetSpace(context.Background(), "tenant", space.ID)
				if err != nil || current.WorkspaceStatus != "stopped" {
					t.Fatalf("preflight changed status: %+v %v", current, err)
				}
				if current.LastError == nil || *current.LastError != failure {
					t.Fatalf("preflight diagnostic lost: got %v want %q", current.LastError, failure)
				}
			}
		})
	}
}

func TestWorkspaceMigrationRouteDoesNotAcquireConflictingWriteLease(t *testing.T) {
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	h := &handler{deps: d, store: NewStore(d), hub: newRunnerHub(d)}
	for _, node := range []string{"source", "target"} {
		if err := d.Gorm.Exec(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,created_at,updated_at) VALUES(?,'tenant',?,?,'computer','offline','/srv/zakura','now','now')`, node, node, node).Error; err != nil {
			t.Fatal(err)
		}
	}
	source := "source"
	space, err := h.store.CreateSpace(context.Background(), "tenant", Space{Name: "Migration route", RuntimeNodeID: &source})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	h.registerWorkspace(router)
	for attempt := 0; attempt < 2; attempt++ {
		req := httptest.NewRequest(http.MethodPost, "/spaces/"+space.ID+"/migrations", strings.NewReader(`{"targetNodeId":"target"}`))
		req = req.WithContext(httpx.WithPrincipal(req.Context(), httpx.Principal{TenantID: "tenant", Role: "owner"}))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, req)
		if response.Code != http.StatusConflict || !strings.Contains(response.Body.String(), "runtime node agent is offline") {
			t.Fatalf("migration rejected its own lease before reaching preflight: %d %s", response.Code, response.Body.String())
		}
		var leases int64
		if err := d.Gorm.Table("computer_workspace_leases").Where("space_id=?", space.ID).Count(&leases).Error; err != nil || leases != 0 {
			t.Fatalf("migration preflight retained lease: %d %v", leases, err)
		}
	}
	foreign := httptest.NewRequest(http.MethodPost, "/spaces/"+space.ID+"/migrations", strings.NewReader(`{"targetNodeId":"target"}`))
	foreign = foreign.WithContext(httpx.WithPrincipal(foreign.Context(), httpx.Principal{TenantID: "tenant", APIKey: true, SpaceID: "other"}))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, foreign)
	if response.Code != http.StatusNotFound {
		t.Fatalf("migration lost Space authorization: %d %s", response.Code, response.Body.String())
	}
}
