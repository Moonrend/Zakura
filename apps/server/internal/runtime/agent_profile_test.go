// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

func TestGetAgentProfileSkipsMCPInventory(t *testing.T) {
	d := testDeps(t)
	token := seedTenant(t, d, "tenant")
	store := NewStore(d)
	space, _ := store.CreateSpace(context.Background(), "tenant", Space{Name: "S"})
	agent, err := store.CreateAgent(context.Background(), "tenant", Agent{Name: "Bot", Description: "helps", SpaceID: space.ID})
	if err != nil {
		t.Fatal(err)
	}
	router := chi.NewRouter()
	RegisterRoutes(router, d)
	server := httptest.NewServer(router)
	defer server.Close()
	endpoint := server.URL + "/api/agents/" + agent.ID

	code, full := doJSON(t, server.Client(), http.MethodGet, endpoint, token, nil)
	if code != 200 {
		t.Fatalf("full read: %d %#v", code, full)
	}
	for _, key := range []string{"tools", "resources", "prompts", "resourceTemplates"} {
		if _, ok := full[key]; !ok {
			t.Fatalf("full read lost %q: %#v", key, full)
		}
	}

	code, profile := doJSON(t, server.Client(), http.MethodGet, endpoint+"?inventory=0", token, nil)
	if code != 200 {
		t.Fatalf("profile read: %d %#v", code, profile)
	}
	if profile["id"] != agent.ID || profile["name"] != "Bot" || profile["description"] != "helps" || profile["spaceId"] != space.ID {
		t.Fatalf("profile fields: %#v", profile)
	}
	for _, key := range []string{"tools", "resources", "prompts", "resourceTemplates"} {
		if _, ok := profile[key]; ok {
			t.Fatalf("profile read still loaded the MCP inventory (%q): %#v", key, profile)
		}
	}
}
