// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/hex"
	"testing"
)

func TestACPProfileFingerprintStableAndPrivate(t *testing.T) {
	profile := func(setup acpSetup) map[string]any {
		launch := resolveACPLaunch(acpProfileForSetup(setup), setup)
		return map[string]any{"setup": setup, "image": acpAdapterImage(setup.ID, setup.PinnedVersion), "command": launch.Command, "args": launch.Args, "env": launch.Env}
	}
	cursor := acpSetup{ID: "cursor", SetupMode: "self"}
	untrusted := acpLaunchFingerprint(profile(cursor))
	cursor.Managed = map[string]string{"cursor_trust_workspace": "true"}
	if acpLaunchFingerprint(profile(cursor)) == untrusted {
		t.Fatal("workspace trust change reused the old process")
	}
	initial := profile(routedSetup("grok"))
	want := acpLaunchFingerprint(initial)
	if digest, err := hex.DecodeString(want); err != nil || len(digest) != 32 {
		t.Fatal("the supervisor must retain only a SHA-256 digest")
	}
	initial["grant"], initial["timestamp"], initial["displayName"] = "one-use", 123, "new label"
	if acpLaunchFingerprint(initial) != want || acpLaunchFingerprint(profile(routedSetup("grok"))) != want {
		t.Fatal("unstable launch identity")
	}
	for name, change := range map[string]func(*acpSetup){
		"auth":     func(s *acpSetup) { s.SetupMode = "oauth" },
		"provider": func(s *acpSetup) { s.ModelProvider = "native" },
		"key":      func(s *acpSetup) { s.Managed["zakura_api_key"] = "new-key" },
		"base":     func(s *acpSetup) { s.Managed["zakura_base_url"] = "https://other.invalid/v1" },
		"version":  func(s *acpSetup) { s.PinnedVersion = "changed" },
		"command":  func(s *acpSetup) { s.Command = "other" },
		"args":     func(s *acpSetup) { s.Args = []string{"--new"} },
		"env":      func(s *acpSetup) { s.Env = map[string]string{"SSL_CERT_FILE": "/other.pem"} },
		"model":    func(s *acpSetup) { s.Managed["model"] = "launch-only-model" },
	} {
		s := routedSetup("grok")
		change(&s)
		if acpLaunchFingerprint(profile(s)) == want {
			t.Errorf("%s did not invalidate process", name)
		}
	}
}

func TestACPProfileFingerprintReplacesStaleAdapter(t *testing.T) {
	m, agent, session := acpAuthHarness(t, &fakeACPAdapter{})
	ctx := context.Background()
	ensure := func() *acpLiveRuntime {
		rt, err := m.ensure(ctx, "tenant", agent.ID, session.ID)
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	first := ensure()
	if ensure() != first {
		t.Fatal("identical profile restarted")
	}
	if err := m.h.saveSpaceACP(ctx, "tenant", agent.SpaceID, map[string]any{"agents": map[string]any{"codex": map[string]any{
		"enabled": true, "command": "fake-adapter", "managed": map[string]any{"api_key": "rotated"},
	}}}); err != nil {
		t.Fatal(err)
	}
	if next := ensure(); next == first || !first.isClosed() || next.launchFingerprint == first.launchFingerprint {
		t.Fatal("key rotation reused the old process")
	}
}
