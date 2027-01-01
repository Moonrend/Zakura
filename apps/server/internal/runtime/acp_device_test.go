// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/computers"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

type deviceRoundTripper func(*http.Request) (*http.Response, error)

func (f deviceRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func deviceResponse(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body)), Header: http.Header{}}
}

type deviceTestRig struct {
	adapter                 atomic.Bool
	launchVerified          atomic.Bool
	blockWrite, resumeWrite chan struct{}
	noCreate, racingLogin   atomic.Bool
	h                       *handler
	space                   Space
	tick                    atomic.Int64
	writes                  atomic.Int64
	polls                   atomic.Int64
	exchanges               atomic.Int64
	private                 atomic.Bool
	failWrite               atomic.Bool
	mu                      sync.Mutex
	auth                    map[string]any
	poll                    func(*http.Request) (*http.Response, error)
	fs                      *acpHomeFixture
	docker                  atomic.Bool
	// extra answers runner methods first when it returns true.
	extra func(method string, params map[string]any) (any, bool, error)
}

func newDeviceTestRig(t *testing.T) *deviceTestRig {
	t.Helper()
	d := testDeps(t)
	seedTenant(t, d, "tenant")
	rig := &deviceTestRig{fs: newACPHomeFixture()}
	rig.tick.Store(time.Now().UTC().Truncate(time.Second).UnixMilli())
	rig.private.Store(true)
	d.Clock = func() time.Time { return time.UnixMilli(rig.tick.Load()).UTC() }
	node := "node"
	space, err := NewStore(d).CreateSpace(context.Background(), "tenant", Space{Name: "S", RuntimeNodeID: &node, WorkspaceKind: "host", EnableComputer: true})
	if err != nil {
		t.Fatal(err)
	}
	rig.space = space
	handle := func(method string, params map[string]any) (any, error) {
		if rig.extra != nil {
			if res, ok, err := rig.extra(method, params); ok {
				return res, err
			}
		}
		switch method {
		case "sys.info":
			return map[string]any{"storageRoot": "/srv/zakura", "version": "test", "kind": "computer", "capabilities": map[string]any{"host": true, "docker": rig.docker.Load(), "privateHomeV1": true, "privateCreateV1": !rig.noCreate.Load(), "privateAtomicFS": rig.private.Load(), "filesystemNoFollowStat": true}}, nil
		case "host.fs.mkdir":
			if params["path"] == "/" {
				return map[string]any{"abs": "/srv/zakura/workspace"}, nil
			}
			fallthrough
		case "host.fs.reserveHome", "host.fs.checkHome", "host.fs.list", "host.fs.stat", "host.fs.read", "host.fs.remove":
			return rig.fs.run(method, params)
		case "host.fs.write":
			if _, credentialWrite := params["base64"]; credentialWrite {
				return nil, fmt.Errorf("unsafe replacing write")
			}
			return rig.fs.run(method, params)
		case "host.fs.privateCreate":
			rig.writes.Add(1)
			if rig.blockWrite != nil {
				close(rig.blockWrite)
				<-rig.resumeWrite
			}
			if params["spaceId"] != space.ID || !regexp.MustCompile(`^/\.zakura/acp/codex(\.p-[0-9a-f]{16})?/managed/[a-f0-9]{48}/\.codex/auth\.json$`).MatchString(params["path"].(string)) || !rig.fs.dirs[path.Dir(path.Dir(params["path"].(string)))] || params["mode"] != float64(384) || params["atomic"] != true {
				return nil, fmt.Errorf("unsafe write target")
			}
			raw, _ := base64.StdEncoding.DecodeString(params["base64"].(string))
			var auth map[string]any
			_ = json.Unmarshal(raw, &auth)
			rig.mu.Lock()
			rig.auth = auth
			rig.mu.Unlock()
			if rig.failWrite.Load() {
				return nil, fmt.Errorf("unconfirmed fixture write")
			}
			if rig.racingLogin.Load() {
				rig.fs.put(params["path"].(string), "concurrent-login")
			}
			if _, exists := rig.fs.files[params["path"].(string)]; exists {
				return map[string]any{"created": false}, nil
			}
			if _, err := rig.fs.run("host.fs.write", params); err != nil {
				return nil, err
			}
			return map[string]any{"created": true, "atomic": true, "mode": 0600}, nil
		default:
			return nil, fmt.Errorf("unexpected runner method %s", method)
		}
	}
	rig.h = codemodeToolHarness(t, d, "rnr_device-codex", func(method string, params map[string]any, emit func(string, string, any)) (any, func()) {
		if rig.adapter.Load() && strings.HasPrefix(method, "docker.") {
			return rig.chatRPC(method, params, emit)
		}
		res, err := handle(method, params)
		if err != nil {
			return err, nil
		}
		return res, nil
	})
	if err = rig.h.saveSpaceACP(context.Background(), "tenant", space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}}}); err != nil {
		t.Fatal(err)
	}
	d.HTTPClient = &http.Client{Transport: deviceRoundTripper(func(r *http.Request) (*http.Response, error) {
		if r.URL.Scheme != "https" || r.URL.Host != "auth.openai.com" {
			return nil, fmt.Errorf("untrusted auth endpoint")
		}
		switch r.URL.Path {
		case "/api/accounts/deviceauth/usercode":
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["client_id"] != codexDeviceClientID || r.Header.Get("Content-Type") != "application/json" {
				return nil, fmt.Errorf("invalid usercode contract")
			}
			return deviceResponse(200, `{"device_auth_id":"server-device-secret","user_code":"ABCD-EFGH","interval":"5"}`), nil
		case "/api/accounts/deviceauth/token":
			rig.polls.Add(1)
			var body map[string]any
			_ = json.NewDecoder(r.Body).Decode(&body)
			if body["device_auth_id"] != "server-device-secret" || body["user_code"] != "ABCD-EFGH" {
				return nil, fmt.Errorf("invalid token poll contract")
			}
			if rig.poll != nil {
				return rig.poll(r)
			}
			return deviceResponse(200, `{"authorization_code":"authorization-secret","code_verifier":"verifier-secret","code_challenge":"challenge"}`), nil
		case "/oauth/token":
			rig.exchanges.Add(1)
			_ = r.ParseForm()
			if r.Form.Get("grant_type") != "authorization_code" || r.Form.Get("client_id") != codexDeviceClientID || r.Form.Get("code") != "authorization-secret" || r.Form.Get("code_verifier") != "verifier-secret" || r.Form.Get("redirect_uri") != codexDeviceIssuer+"/deviceauth/callback" {
				return nil, fmt.Errorf("invalid OAuth exchange contract")
			}
			jwt := "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"email":"example-user@example.test","https://api.openai.com/auth":{"chatgpt_account_id":"account-1"}}`)) + ".signature"
			body, _ := json.Marshal(map[string]any{"expires_in": 3600, "id_token": jwt, "access_token": "access-secret", "refresh_token": "refresh-secret"})
			return deviceResponse(200, string(body)), nil
		default:
			return nil, fmt.Errorf("unexpected auth path %s", r.URL.Path)
		}
	})}
	seedTestUser(t, rig.h, "user", "device@example.test")
	now := runtimeTimeString(d.Clock())
	if _, err := d.DB.Exec(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES('membership','tenant','user','member','active',?,?)`, now, now); err != nil {
		t.Fatal(err)
	}
	return rig
}
func (r *deviceTestRig) advance(d time.Duration) { r.tick.Add(d.Milliseconds()) }
func (r *deviceTestRig) start(t *testing.T) acpDevicePublic {
	t.Helper()
	a, err := r.h.startACPDeviceAttempt(context.Background(), "user", "tenant", r.space.ID, "codex")
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestACPIndependentDeviceAccounts(t *testing.T) {
	r := newDeviceTestRig(t)
	ctx := context.Background()
	ids := []string{"codex.p-1111111111111111", "codex.p-2222222222222222"}
	entries := map[string]any{}
	for _, id := range ids {
		entries[id] = map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native"}
	}
	raw := map[string]any{"agents": entries}
	if err := r.h.saveSpaceACP(ctx, "tenant", r.space.ID, raw); err != nil {
		t.Fatal(err)
	}
	homes := map[string]bool{}
	for _, id := range ids {
		if acpAdapterImage(id, "") != acpAdapterImage("codex", "") {
			t.Fatal("image not shared")
		}
		attempt, err := r.h.startACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, id)
		if err != nil || attempt.Status != "pending" {
			t.Fatal(err, attempt.Status)
		}
		r.advance(6 * time.Second)
		result, err := r.h.pollACPDeviceAttempt(ctx, "user", "tenant", r.space.ID, id, attempt.AttemptID)
		if err != nil || result.Status != "success" {
			t.Fatal(err, result.Status, result.Error)
		}
		target, err := r.h.codexDeviceTarget(ctx, "tenant", r.space.ID, id)
		if err != nil {
			t.Fatal(err)
		}
		target.setup.DisplayName = "renamed"
		b, err := r.h.lookupACPHome(ctx, target.runner, target.exec, target.setup, "user:user", false)
		if err != nil || b.candidate || homes[b.fs.home] || !strings.Contains(b.fs.home, "/"+id+"/") {
			t.Fatal("account directory not restored", err)
		}
		var digest, label string
		if err := r.h.deps.DB.QueryRow("SELECT credential_digest, account_label FROM acp_active_homes WHERE scope_hash=?", b.record.ScopeHash).Scan(&digest, &label); err != nil || digest != "" || label != "" {
			t.Fatal("unexpected credential metadata", err)
		}
		// Simulate a binding created before CLI files became opaque.
		legacy := acpHomeMAC(r.h.deps.Secret, "credential", b.fs.scope, "old-content")
		sig := acpHomeMAC(r.h.deps.Secret, "active", b.record.ScopeHash, b.record.DirectoryID, legacy, b.record.ExpiresAt)
		if _, err := r.h.deps.DB.Exec(`UPDATE acp_active_homes SET credential_digest=?, signature=?, account_label='example-user' WHERE scope_hash=?`, legacy, sig, b.record.ScopeHash); err != nil {
			t.Fatal(err)
		}
		old, err := r.h.lookupACPHome(ctx, target.runner, target.exec, target.setup, "user:user", false)
		if err != nil || old.candidate || old.fs.home != b.fs.home {
			t.Fatal("legacy binding lost", err)
		}
		homes[b.fs.home] = true
	}
	for _, user := range []string{"user", "other-user"} {
		viewer := httpx.WithPrincipal(ctx, httpx.Principal{TenantID: "tenant", UserID: user})
		if _, _, err := r.h.acpSpaceRunner(viewer, r.space.TenantID, r.space.ID); err != nil {
			t.Fatal("account viewer", err)
		}
		view := r.h.accountConfig(viewer, r.space, raw)
		matches := 0
		for _, p := range view["profiles"].([]acpPublicProfile) {
			if strings.HasSuffix(p.DisplayName, " · example-user") {
				matches++
			}
		}
		// Logins belong to the Space: every member sees the Space account.
		if matches != 2 {
			t.Fatalf("viewer %s saw %d account labels", user, matches)
		}
	}
}

func TestCodexDeviceFlowKeepsSecretsServerSideAndSavesPrivateHOME(t *testing.T) {
	rig := newDeviceTestRig(t)
	a := rig.start(t)
	raw, _ := json.Marshal(a)
	if strings.Contains(string(raw), "server-device-secret") || a.UserCode != "ABCD-EFGH" || a.VerificationURI != codexDeviceIssuer+"/codex/device" {
		t.Fatalf("public attempt %#v", a)
	}
	stored, err := rig.h.acpDeviceLoad(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	if stored.EncryptedPayload == "" || strings.Contains(stored.EncryptedPayload, "server-device-secret") {
		t.Fatal("device code not encrypted")
	}
	if _, err = computers.OpenCredentials(rig.h.deps.Secret, "tenant", rig.space.ID, "acp-device:other", stored.EncryptedPayload); err == nil {
		t.Fatal("envelope identity not bound")
	}
	if _, err = rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID); err != nil {
		t.Fatal(err)
	}
	if rig.polls.Load() != 0 {
		t.Fatal("interval not enforced")
	}
	rig.advance(6 * time.Second)
	// Reconstructed handler over the same DB can resume pending encrypted attempts.
	fresh := &handler{deps: rig.h.deps, store: rig.h.store, hub: rig.h.hub}
	a, err = fresh.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	if a.Status != "success" || rig.writes.Load() != 1 || rig.exchanges.Load() != 1 {
		t.Fatalf("flow %#v writes %d", a, rig.writes.Load())
	}
	rig.mu.Lock()
	auth := rig.auth
	rig.mu.Unlock()
	tokens := auth["tokens"].(map[string]any)
	if auth["auth_mode"] != "chatgpt" || auth["OPENAI_API_KEY"] != nil || tokens["account_id"] != "account-1" || tokens["access_token"] != "access-secret" {
		t.Fatalf("wrong auth.json schema %#v", auth)
	}
	stored, err = rig.h.acpDeviceLoad(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || stored.EncryptedPayload != "" {
		t.Fatal("terminal attempt retains code", err)
	}
	raw, _ = json.Marshal(a)
	if strings.Contains(string(raw), "secret") || strings.Contains(string(raw), "token") {
		t.Fatalf("token leaked %s", raw)
	}
}

func TestCodexDeviceStartCanBeObservedAndCancelled(t *testing.T) {
	for _, tc := range []struct{ name, interval string }{
		{"string", `"7"`},
		{"number", `7`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rig := newDeviceTestRig(t)
			ctx := context.Background()
			var observed *acpDevicePublic
			rig.h.deps.HTTPClient.Transport = deviceRoundTripper(func(_ *http.Request) (*http.Response, error) {
				var err error
				observed, err = rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
				if err != nil {
					return nil, err
				}
				return deviceResponse(200, `{"device_auth_id":"fixture","user_code":"EXAMPLE","interval":`+tc.interval+`}`), nil
			})
			view := rig.start(t)
			if observed == nil || observed.AttemptID != view.AttemptID || observed.Status != "pending" || observed.NextPollAt != "" || observed.UserCode != "" {
				t.Fatal("checking the attempt while obtaining its code interrupted the start or exposed the watchdog")
			}
			if view.Interval != 7 || view.NextPollAt == "" || view.Status != "pending" {
				t.Fatalf("invalid returned polling interval for %s", tc.interval)
			}
			if err := rig.h.cancelACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", view.AttemptID); err != nil {
				t.Fatal(err)
			}
			view, err := rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", view.AttemptID)
			if err != nil || view.Status != "error" || view.Code != "auth_cancelled" || view.UserCode != "" || view.VerificationURI != "" {
				t.Fatal("cancelled attempt did not clear the login challenge", err)
			}
		})
	}
}

func TestCodexDeviceRepeatedCancelOnlyReleasesItsOwnClaim(t *testing.T) {
	rig := newDeviceTestRig(t)
	ctx := context.Background()
	old := rig.start(t)
	stored, err := rig.h.acpDeviceLoad(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a crash between recording cancellation and releasing the claim.
	if err := rig.h.acpDeviceCAS(ctx, &stored, map[string]any{"status": "cancelled", "encrypted_payload": "", "user_code": "", "verification_uri": ""}); err != nil {
		t.Fatal(err)
	}
	cancel := func() {
		t.Helper()
		if err := rig.h.cancelACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	current := rig.start(t)
	cancel()
	if err := rig.h.renewACPAuthLock(ctx, "tenant", rig.space.ID, "codex", current.AttemptID, time.Minute); err != nil {
		t.Fatal("late cancellation released the new claim", err)
	}
}

func TestCodexDeviceReplacementFencesInFlightPoll(t *testing.T) {
	rig := newDeviceTestRig(t)
	entered, release := make(chan context.Context, 1), make(chan struct{})
	rig.poll = func(req *http.Request) (*http.Response, error) {
		entered <- req.Context()
		<-release
		return deviceResponse(200, `{"authorization_code":"authorization-secret","code_verifier":"verifier-secret"}`), nil
	}
	a := rig.start(t)
	rig.advance(6 * time.Second)
	finished := make(chan error, 1)
	go func() {
		_, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
		finished <- err
	}()
	pollCtx := <-entered
	next := rig.start(t)
	if pollCtx.Err() == nil {
		t.Error("replacement did not stop the provider request")
	}
	close(release)
	<-finished
	if token, _ := authLockOwner(t, rig.h.deps, rig.space.ID, "codex"); token != next.AttemptID {
		t.Fatal("superseded poll released the new login")
	}
	if rig.writes.Load() != 0 || rig.exchanges.Load() != 0 {
		t.Fatal("cancelled poll redeemed or wrote credentials")
	}
	stored, err := rig.h.acpDeviceLoad(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || stored.Status != "cancelled" || stored.EncryptedPayload != "" {
		t.Fatal(stored, err)
	}
}

func TestCodexDeviceLoginReplacesLegacyFailures(t *testing.T) {
	for _, status := range []string{"unknown", "persisting"} {
		t.Run(status, func(t *testing.T) {
			rig := newDeviceTestRig(t)
			old := rig.start(t)
			if err := rig.h.deps.Gorm.Table(acpDeviceTable).Where("id=?", old.AttemptID).Update("status", status).Error; err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			if status == "unknown" {
				if current, err := rig.h.currentACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex"); err != nil || current != nil {
					t.Fatal("old failure still displayed as current", current, err)
				}
			}
			fresh := rig.start(t)
			stored, err := rig.h.acpDeviceLoad(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID)
			if err != nil || stored.Status != "cancelled" || stored.EncryptedPayload != "" || stored.UserCode != "" || stored.VerificationURI != "" {
				t.Fatal("replacement left old credentials or a live challenge", err)
			}
			rig.complete(t, fresh)
		})
	}
}

func TestCodexDeviceAttemptsScopeExpiryPolicyAndSecureWritePreflight(t *testing.T) {
	rig := newDeviceTestRig(t)
	ctx := context.Background()
	if _, err := rig.h.startACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "claude"); err == nil {
		t.Fatal("non-Codex profile accepted")
	}
	old := rig.start(t)
	a := rig.start(t)
	if prior, err := rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", old.AttemptID); err != nil || prior.Code != "auth_cancelled" || prior.UserCode != "" || a.AttemptID == old.AttemptID {
		t.Fatalf("old login was not cancelled: %+v %v", prior, err)
	}
	if _, err := rig.h.pollACPDeviceAttempt(ctx, "other-user", "tenant", rig.space.ID, "codex", a.AttemptID); err == nil {
		t.Fatal("cross-user poll accepted")
	}
	if err := rig.h.cancelACPDeviceAttempt(ctx, "other-user", "tenant", rig.space.ID, "codex", a.AttemptID); err == nil {
		t.Fatal("cross-user cancel accepted")
	}
	rig.advance(16 * time.Minute)
	a, err := rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "unknown" || a.Code != acpAuthCodeTimeout || rig.polls.Load() != 0 {
		t.Fatal(a, err)
	}
	a = rig.start(t)
	rig.private.Store(false)
	rig.advance(6 * time.Second)
	a, err = rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || a.Code != acpAuthCodeFailed || rig.writes.Load() != 0 {
		t.Fatal("old runner received tokens", a, err)
	}
}

func TestCodexDeviceIsolatedLostReplyNeverReplays(t *testing.T) {
	rig := newDeviceTestRig(t)
	a := rig.start(t)
	rig.failWrite.Store(true)
	rig.advance(6 * time.Second)
	a, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" {
		t.Fatal(a, err)
	}
	rig.failWrite.Store(false)
	assertACPHomeReleased(t, rig)
	a, err = rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || a.Code != acpAuthCodeFailed || rig.writes.Load() != 1 {
		t.Fatal("unknown replayed", a, err)
	}
	if rig.start(t).Status != "pending" {
		t.Fatal("retry blocked")
	}
}

func TestCodexDeviceInterruptedPersistingAllowsRetryWithoutReplay(t *testing.T) {
	rig := newDeviceTestRig(t)
	a := rig.start(t)
	if err := rig.h.deps.Gorm.Table(acpDeviceTable).Where("id=?", a.AttemptID).Updates(map[string]any{"status": "persisting", "next_poll_at": runtimeTimeString(rig.h.store.now().Add(time.Minute))}).Error; err != nil {
		t.Fatal(err)
	}
	rig.advance(2 * time.Minute)
	a, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || a.Code != acpAuthCodeFailed || rig.writes.Load() != 0 {
		t.Fatal(a, err)
	}
	stored, err := rig.h.acpDeviceLoad(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || stored.EncryptedPayload != "" {
		t.Fatal("interrupted write retained secret", err)
	}
	assertACPHomeReleased(t, rig)
	rig.complete(t, rig.start(t))
}

func TestCodexDeviceRegionDenialReleasesProfileForNativeLogin(t *testing.T) {
	for _, stage := range []string{"/api/accounts/deviceauth/usercode", "/api/accounts/deviceauth/token", "/oauth/token"} {
		t.Run(stage, func(t *testing.T) {
			rig := newDeviceTestRig(t)
			ctx := context.Background()
			original := rig.h.deps.HTTPClient.Transport
			rig.h.deps.HTTPClient.Transport = deviceRoundTripper(func(r *http.Request) (*http.Response, error) {
				if r.URL.Path == stage {
					return deviceResponse(403, `{"error":{"code":"unsupported_country_region_territory","message":"private diagnostic"}}`), nil
				}
				return original.RoundTrip(r)
			})
			a, err := rig.h.startACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex")
			if stage == "/api/accounts/deviceauth/usercode" {
				w := httptest.NewRecorder()
				rig.h.codexDeviceError(w, err)
				if w.Code != http.StatusConflict || !strings.Contains(w.Body.String(), codexServerRegionCode) || strings.Contains(w.Body.String(), "private") {
					t.Fatal(w.Code, w.Body.String())
				}
			} else {
				if err != nil {
					t.Fatal(err)
				}
				rig.advance(6 * time.Second)
				a, err = rig.h.pollACPDeviceAttempt(ctx, "user", "tenant", rig.space.ID, "codex", a.AttemptID)
				if err != nil || a.Status != acpLoginError || a.Code != codexServerRegionCode || a.UserCode != "" {
					t.Fatal(a, err)
				}
			}
			var stored acpDeviceAttempt
			if err := rig.h.deps.Gorm.Table(acpDeviceTable).Take(&stored).Error; err != nil || stored.Status != "failed" || stored.EncryptedPayload != "" || stored.Error != errCodexServerRegion.Error() || rig.writes.Load() != 0 {
				t.Fatal("denial left device state", err)
			}
			target, err := rig.h.resolveACPLogin(ctx, "tenant", rig.space.ID, "codex")
			if err != nil {
				t.Fatal(err)
			}
			actor := httpx.Principal{TenantID: "tenant", UserID: "user", OAuth: true, OAuthScope: "api", OAuthExpiresAt: rig.h.store.now().Add(time.Hour)}
			if _, err = rig.h.issueACPLoginTicket(ctx, target, actor); err != nil {
				t.Fatal("native ticket after device denial", err)
			}
		})
	}
}

func TestCodexDevicePollPendingAndProfileChanges(t *testing.T) {
	rig := newDeviceTestRig(t)
	rig.poll = func(*http.Request) (*http.Response, error) {
		return deviceResponse(403, `{"error":"private upstream diagnostic"}`), nil
	}
	a := rig.start(t)
	rig.advance(6 * time.Second)
	a, err := rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "pending" {
		t.Fatal(a, err)
	}
	if err = rig.h.saveSpaceACP(context.Background(), "tenant", rig.space.ID, map[string]any{"agents": map[string]any{"codex": map[string]any{"enabled": true, "setupMode": "oauth", "modelProvider": "native", "pinnedVersion": "changed"}}}); err != nil {
		t.Fatal(err)
	}
	rig.advance(6 * time.Second)
	a, err = rig.h.pollACPDeviceAttempt(context.Background(), "user", "tenant", rig.space.ID, "codex", a.AttemptID)
	if err != nil || a.Status != "error" || a.Code != acpAuthCodeFailed || rig.writes.Load() != 0 {
		t.Fatal("changed profile used", a, err)
	}
}
