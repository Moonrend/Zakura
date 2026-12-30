package identity_test

import (
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/identity"
	"github.com/go-chi/chi/v5"
)

const mfaTestPassword = "setup-password-123"

// nextTOTP moves the test clock to the next 30-second step and returns its
// code, since each step is accepted only once.
func nextTOTP(deps *appdeps.Dependencies, secret string) string {
	later := deps.Clock().Add(30 * time.Second)
	deps.Clock = func() time.Time { return later }
	return testTOTP(secret, later)
}

// enrollTOTP runs start+enable for a session and returns the secret and recovery codes.
func enrollTOTP(t *testing.T, deps *appdeps.Dependencies, r http.Handler, session string, startBody map[string]any) (string, []string) {
	t.Helper()
	if startBody == nil {
		startBody = map[string]any{}
	}
	start := call(t, r, http.MethodPost, "/api/me/mfa/totp/start", startBody, session)
	if start.Code != 200 {
		t.Fatalf("totp start: %d %s", start.Code, start.Body.String())
	}
	var setup struct {
		Secret string `json:"secret"`
	}
	decode(t, start, &setup)
	enable := call(t, r, http.MethodPost, "/api/me/mfa/totp/enable", map[string]any{"code": nextTOTP(deps, setup.Secret)}, session)
	if enable.Code != 200 {
		t.Fatalf("totp enable: %d %s", enable.Code, enable.Body.String())
	}
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	decode(t, enable, &out)
	if len(out.RecoveryCodes) != 10 {
		t.Fatalf("expected 10 recovery codes: %s", enable.Body.String())
	}
	return setup.Secret, out.RecoveryCodes
}

func mfaLoginTicket(t *testing.T, r http.Handler, email string) string {
	t.Helper()
	login := call(t, r, http.MethodPost, "/api/auth/login", map[string]any{"email": email, "password": mfaTestPassword}, "")
	var challenge struct {
		Required bool   `json:"mfaRequired"`
		Ticket   string `json:"mfaTicket"`
	}
	decode(t, login, &challenge)
	if !challenge.Required || challenge.Ticket == "" {
		t.Fatalf("expected MFA challenge: %s", login.Body.String())
	}
	return challenge.Ticket
}

func completeMFA(t *testing.T, r http.Handler, email string, body map[string]any) int {
	t.Helper()
	body["ticket"] = mfaLoginTicket(t, r, email)
	return call(t, r, http.MethodPost, "/api/auth/mfa/complete", body, "").Code
}

func recoveryRemaining(t *testing.T, r http.Handler, session string) (int, int) {
	t.Helper()
	rr := call(t, r, http.MethodGet, "/api/me/mfa", nil, session)
	var out struct {
		Remaining int `json:"recoveryRemaining"`
		Total     int `json:"recoveryTotal"`
	}
	decode(t, rr, &out)
	return out.Remaining, out.Total
}

func TestRecoveryCodesAreSingleUseAndCounted(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "recovery-count@example.com"
	session := setupUser(t, r, email, "Recovery Team")
	secret, codes := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d %s", on.Code, on.Body.String())
	}
	if remaining, total := recoveryRemaining(t, r, session); remaining != 10 || total != 10 {
		t.Fatalf("fresh codes: remaining=%d total=%d", remaining, total)
	}

	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": codes[0]}); code != 200 {
		t.Fatalf("login with recovery code: %d", code)
	}
	if remaining, _ := recoveryRemaining(t, r, session); remaining != 9 {
		t.Fatalf("remaining after one use = %d, want 9", remaining)
	}
	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": codes[0]}); code != 400 {
		t.Fatalf("reused recovery code accepted: %d", code)
	}
	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": " " + strings.ToLower(codes[1]) + " "}); code != 200 {
		t.Fatalf("lower-case recovery code: %d", code)
	}
	if remaining, _ := recoveryRemaining(t, r, session); remaining != 8 {
		t.Fatalf("remaining after two uses = %d, want 8", remaining)
	}

	// Two concurrent uses of one code: exactly one may succeed.
	tickets := []string{mfaLoginTicket(t, r, email), mfaLoginTicket(t, r, email)}
	var wg sync.WaitGroup
	results := make([]int, len(tickets))
	for i, ticket := range tickets {
		wg.Add(1)
		go func(i int, ticket string) {
			defer wg.Done()
			results[i] = call(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": ticket, "recoveryCode": codes[2]}, "").Code
		}(i, ticket)
	}
	wg.Wait()
	if ok := (results[0] == 200) != (results[1] == 200); !ok {
		t.Fatalf("concurrent reuse results = %v, want exactly one 200", results)
	}
	if remaining, _ := recoveryRemaining(t, r, session); remaining != 7 {
		t.Fatalf("remaining after concurrent use = %d, want 7", remaining)
	}

	rotate := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": nextTOTP(deps, secret)}, session)
	if rotate.Code != 200 {
		t.Fatalf("rotate: %d %s", rotate.Code, rotate.Body.String())
	}
	var rotated struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	decode(t, rotate, &rotated)
	if remaining, total := recoveryRemaining(t, r, session); remaining != 10 || total != 10 {
		t.Fatalf("after rotate: remaining=%d total=%d", remaining, total)
	}
	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": codes[3]}); code != 400 {
		t.Fatalf("pre-rotation recovery code accepted: %d", code)
	}
	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": rotated.RecoveryCodes[0]}); code != 200 {
		t.Fatalf("rotated recovery code rejected: %d", code)
	}

	var jsonCopy string
	if err := deps.DB.QueryRow(`SELECT recovery_codes_json FROM users WHERE email=?`, email).Scan(&jsonCopy); err != nil || jsonCopy != "[]" {
		t.Fatalf("recovery_codes_json must stay empty, got %q err=%v", jsonCopy, err)
	}

	if off := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": false, "totp": nextTOTP(deps, secret)}, session); off.Code != 200 {
		t.Fatalf("disable 2FA: %d %s", off.Code, off.Body.String())
	}
	if disable := call(t, r, http.MethodPost, "/api/me/mfa/totp/disable", map[string]any{"recoveryCode": rotated.RecoveryCodes[1]}, session); disable.Code != 200 {
		t.Fatalf("disable TOTP with recovery code: %d %s", disable.Code, disable.Body.String())
	}
	var rows int
	if err := deps.DB.QueryRow(`SELECT COUNT(*) FROM user_recovery_codes`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("recovery codes left after disabling TOTP: %d err=%v", rows, err)
	}
}

func TestReplacingAuthenticatorRequiresCurrentFactor(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "replace-totp@example.com"
	session := setupUser(t, r, email, "Replace Team")
	// First enrollment needs no proof; the web UI sends no body.
	firstStart := call(t, r, http.MethodPost, "/api/me/mfa/totp/start", nil, session)
	if firstStart.Code != 200 {
		t.Fatalf("first start without body: %d %s", firstStart.Code, firstStart.Body.String())
	}
	if cancel := call(t, r, http.MethodPost, "/api/me/mfa/totp/cancel", nil, session); cancel.Code != 200 {
		t.Fatalf("cancel: %d", cancel.Code)
	}
	oldSecret, oldCodes := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d %s", on.Code, on.Body.String())
	}

	for name, body := range map[string]any{"no body": nil, "empty": map[string]any{}, "wrong code": map[string]any{"code": "000000"}, "wrong recovery": map[string]any{"recoveryCode": "ZZZZ-ZZZZ"}} {
		if rr := call(t, r, http.MethodPost, "/api/me/mfa/totp/start", body, session); rr.Code != 400 {
			t.Fatalf("replace start (%s) = %d %s, want 400", name, rr.Code, rr.Body.String())
		}
	}

	var userTotpBefore string
	if err := deps.DB.QueryRow(`SELECT secret_enc FROM user_totp`).Scan(&userTotpBefore); err != nil {
		t.Fatal(err)
	}
	start := call(t, r, http.MethodPost, "/api/me/mfa/totp/start", map[string]any{"code": nextTOTP(deps, oldSecret)}, session)
	if start.Code != 200 {
		t.Fatalf("replace start with current code: %d %s", start.Code, start.Body.String())
	}
	var setup struct {
		Secret string `json:"secret"`
	}
	decode(t, start, &setup)
	var userTotpAfter string
	if err := deps.DB.QueryRow(`SELECT secret_enc FROM user_totp WHERE enabled_at IS NOT NULL`).Scan(&userTotpAfter); err != nil || userTotpAfter != userTotpBefore {
		t.Fatalf("starting replacement touched the active user_totp secret (err=%v)", err)
	}
	// The old authenticator keeps working until the new one is confirmed.
	if code := completeMFA(t, r, email, map[string]any{"totp": nextTOTP(deps, oldSecret)}); code != 200 {
		t.Fatalf("old authenticator rejected before confirmation: %d", code)
	}
	if enable := call(t, r, http.MethodPost, "/api/me/mfa/totp/enable", map[string]any{"code": nextTOTP(deps, oldSecret)}, session); enable.Code != 400 {
		t.Fatalf("confirmed new authenticator with the old secret: %d %s", enable.Code, enable.Body.String())
	}
	if enable := call(t, r, http.MethodPost, "/api/me/mfa/totp/enable", map[string]any{"code": nextTOTP(deps, setup.Secret)}, session); enable.Code != 200 {
		t.Fatalf("confirm new authenticator: %d %s", enable.Code, enable.Body.String())
	}
	if code := completeMFA(t, r, email, map[string]any{"totp": nextTOTP(deps, oldSecret)}); code != 400 {
		t.Fatalf("old authenticator still accepted after replacement: %d", code)
	}
	if code := completeMFA(t, r, email, map[string]any{"recoveryCode": oldCodes[0]}); code != 400 {
		t.Fatalf("old recovery code still accepted after replacement: %d", code)
	}
	if code := completeMFA(t, r, email, map[string]any{"totp": nextTOTP(deps, setup.Secret)}); code != 200 {
		t.Fatalf("new authenticator rejected: %d", code)
	}

	// A user who lost the authenticator can replace it with a recovery code.
	_, newCodes := enrollTOTP(t, deps, r, session, map[string]any{"recoveryCode": mustNewRecovery(t, deps, r, session, setup.Secret)})
	if len(newCodes) != 10 {
		t.Fatalf("recovery-code replacement returned %d codes", len(newCodes))
	}
}

func mustNewRecovery(t *testing.T, deps *appdeps.Dependencies, r http.Handler, session, secret string) string {
	t.Helper()
	rotate := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": nextTOTP(deps, secret)}, session)
	var out struct {
		RecoveryCodes []string `json:"recoveryCodes"`
	}
	decode(t, rotate, &out)
	if len(out.RecoveryCodes) == 0 {
		t.Fatalf("rotate: %d %s", rotate.Code, rotate.Body.String())
	}
	return out.RecoveryCodes[0]
}

func TestEnrollmentTicketCannotReplaceEnabledAuthenticator(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "ticket-replace@example.com"
	session := setupUser(t, r, email, "Ticket Team")
	if policy := call(t, r, http.MethodPut, "/api/tenant/identity/mfa", map[string]any{"policy": "all"}, session); policy.Code != 200 {
		t.Fatalf("policy: %d %s", policy.Code, policy.Body.String())
	}
	login := call(t, r, http.MethodPost, "/api/auth/login", map[string]any{"email": email, "password": mfaTestPassword}, "")
	var enrollment struct {
		Ticket string `json:"mfaEnrollmentTicket"`
	}
	decode(t, login, &enrollment)
	if enrollment.Ticket == "" {
		t.Fatalf("expected enrollment ticket: %s", login.Body.String())
	}
	enrollTOTP(t, deps, r, session, nil)
	if start := call(t, r, http.MethodPost, "/api/auth/mfa/enrollment/totp/start", map[string]any{"ticket": enrollment.Ticket}, ""); start.Code != 409 {
		t.Fatalf("stale enrollment ticket started replacement: %d %s", start.Code, start.Body.String())
	}
	if complete := call(t, r, http.MethodPost, "/api/auth/mfa/enrollment/totp/complete", map[string]any{"ticket": enrollment.Ticket, "code": "000000"}, ""); complete.Code != 409 {
		t.Fatalf("stale enrollment ticket completed replacement: %d %s", complete.Code, complete.Body.String())
	}
}
