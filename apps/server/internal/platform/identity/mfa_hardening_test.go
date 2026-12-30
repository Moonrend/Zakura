package identity_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/identity"
	"github.com/go-chi/chi/v5"
)

func userID(t *testing.T, deps *appdeps.Dependencies, email string) string {
	t.Helper()
	var id string
	if err := deps.DB.QueryRow(`SELECT id FROM users WHERE email=?`, email).Scan(&id); err != nil {
		t.Fatal(err)
	}
	return id
}

func addTestPasskey(t *testing.T, deps *appdeps.Dependencies, uid, id string) {
	t.Helper()
	if _, err := deps.DB.Exec(`INSERT INTO user_webauthn_credentials(id,user_id,name,credential_id,public_key,counter,transports_json,created_at) VALUES(?,?,'Key',?,'{}',0,'[]','2026-12-17T00:00:00Z')`, id, uid, "cred-"+id); err != nil {
		t.Fatal(err)
	}
}

func enableEmailMFA(t *testing.T, deps *appdeps.Dependencies, r http.Handler, session string, sent *string) {
	t.Helper()
	if start := call(t, r, http.MethodPost, "/api/me/mfa/email/start", map[string]any{}, session); start.Code != 200 {
		t.Fatalf("email start: %d %s", start.Code, start.Body.String())
	}
	if enable := call(t, r, http.MethodPost, "/api/me/mfa/email/enable", map[string]any{"code": extractEmailCode(*sent)}, session); enable.Code != 200 {
		t.Fatalf("email enable: %d %s", enable.Code, enable.Body.String())
	}
}

// Each factor the web UI picks (code-field.tsx reauthMethod: authenticator,
// else email code, else password) must be the one the server accepts.
func TestPasskeyDeletionAcceptsTheProofTheUISends(t *testing.T) {
	t.Run("authenticator", func(t *testing.T) {
		deps := testDeps(t)
		r := chi.NewRouter()
		identity.RegisterRoutes(r, deps)
		session := setupUser(t, r, "pk-totp@example.com", "PK TOTP")
		secret, codes := enrollTOTP(t, deps, r, session, nil)
		uid := userID(t, deps, "pk-totp@example.com")
		addTestPasskey(t, deps, uid, "pk-1")
		addTestPasskey(t, deps, uid, "pk-2")
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"currentPassword": mfaTestPassword}, session); rr.Code != 400 {
			t.Fatalf("password accepted while an authenticator is enabled: %d %s", rr.Code, rr.Body.String())
		}
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"totp": nextTOTP(deps, secret)}, session); rr.Code != 200 {
			t.Fatalf("delete with authenticator code: %d %s", rr.Code, rr.Body.String())
		}
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-2", map[string]any{"recoveryCode": codes[0]}, session); rr.Code != 200 {
			t.Fatalf("delete with recovery code: %d %s", rr.Code, rr.Body.String())
		}
	})
	t.Run("email code", func(t *testing.T) {
		deps := testDeps(t)
		var sent string
		deps.SendTransactionalEmail = func(_ context.Context, _, _, _, text string) error { sent = text; return nil }
		r := chi.NewRouter()
		identity.RegisterRoutes(r, deps)
		session := setupUser(t, r, "pk-email@example.com", "PK Email")
		enableEmailMFA(t, deps, r, session, &sent)
		addTestPasskey(t, deps, userID(t, deps, "pk-email@example.com"), "pk-1")
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"currentPassword": mfaTestPassword}, session); rr.Code != 400 {
			t.Fatalf("password accepted while email codes are enabled: %d %s", rr.Code, rr.Body.String())
		}
		later := deps.Clock().Add(2 * time.Minute)
		deps.Clock = func() time.Time { return later }
		if rr := call(t, r, http.MethodPost, "/api/me/mfa/email/challenge", nil, session); rr.Code != 200 {
			t.Fatalf("email challenge: %d %s", rr.Code, rr.Body.String())
		}
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"emailCode": extractEmailCode(sent)}, session); rr.Code != 200 {
			t.Fatalf("delete with email code: %d %s", rr.Code, rr.Body.String())
		}
	})
	t.Run("password", func(t *testing.T) {
		deps := testDeps(t)
		r := chi.NewRouter()
		identity.RegisterRoutes(r, deps)
		session := setupUser(t, r, "pk-pw@example.com", "PK Password")
		addTestPasskey(t, deps, userID(t, deps, "pk-pw@example.com"), "pk-1")
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"currentPassword": "wrong-password"}, session); rr.Code != 400 {
			t.Fatalf("wrong password accepted: %d %s", rr.Code, rr.Body.String())
		}
		if rr := call(t, r, http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"currentPassword": mfaTestPassword}, session); rr.Code != 200 {
			t.Fatalf("delete with password: %d %s", rr.Code, rr.Body.String())
		}
	})
}

func TestSessionSecondFactorAttemptsAreCapped(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "cap@example.com"
	session := setupUser(t, r, email, "Cap Team")
	secret, _ := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d", on.Code)
	}
	addTestPasskey(t, deps, userID(t, deps, email), "pk-1")
	// One wrong guess on each re-verification endpoint; they share the cap.
	wrong := []struct {
		method, path string
		body         map[string]any
	}{
		{http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": false, "totp": "000000"}},
		{http.MethodPost, "/api/me/mfa/totp/disable", map[string]any{"code": "000000"}},
		{http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": "000000"}},
		{http.MethodDelete, "/api/me/mfa/webauthn/pk-1", map[string]any{"totp": "000000"}},
		{http.MethodPost, "/api/me/mfa/totp/start", map[string]any{"code": "000000"}},
	}
	for _, c := range wrong {
		if rr := call(t, r, c.method, c.path, c.body, session); rr.Code != 400 {
			t.Fatalf("%s %s wrong code: %d %s", c.method, c.path, rr.Code, rr.Body.String())
		}
	}
	limited := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": nextTOTP(deps, secret)}, session)
	if limited.Code != 429 || !strings.Contains(limited.Body.String(), "15 分钟") {
		t.Fatalf("6th attempt with a valid code = %d %s, want 429", limited.Code, limited.Body.String())
	}
	// Sign-in has its own counter, so this does not lock the account out.
	if code := completeMFA(t, r, email, map[string]any{"totp": nextTOTP(deps, secret)}); code != 200 {
		t.Fatalf("login blocked by the in-session cap: %d", code)
	}
	later := deps.Clock().Add(16 * time.Minute)
	deps.Clock = func() time.Time { return later }
	if rr := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": nextTOTP(deps, secret)}, session); rr.Code != 200 {
		t.Fatalf("valid code after the window: %d %s", rr.Code, rr.Body.String())
	}
}

func TestLoginSecondFactorCapSpansTickets(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "login-cap@example.com"
	session := setupUser(t, r, email, "Login Cap")
	secret, _ := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d", on.Code)
	}
	// A fresh ticket per guess used to reset the cap; the per-user one does not.
	for i := 0; i < 5; i++ {
		if code := completeMFA(t, r, email, map[string]any{"totp": "000000"}); code != 400 {
			t.Fatalf("wrong guess %d: %d", i+1, code)
		}
	}
	if code := completeMFA(t, r, email, map[string]any{"totp": nextTOTP(deps, secret)}); code != 429 {
		t.Fatalf("6th login guess on a new ticket = %d, want 429", code)
	}
}

func TestTOTPCodeIsAcceptedOncePerStep(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "replay@example.com"
	session := setupUser(t, r, email, "Replay Team")
	secret, _ := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d", on.Code)
	}
	// The code that confirmed enrollment cannot sign in.
	enrollCode := testTOTP(secret, deps.Clock())
	if code := completeMFA(t, r, email, map[string]any{"totp": enrollCode}); code != 400 {
		t.Fatalf("enrollment code replayed at login: %d", code)
	}
	code := nextTOTP(deps, secret)
	if got := completeMFA(t, r, email, map[string]any{"totp": code}); got != 200 {
		t.Fatalf("fresh code rejected: %d", got)
	}
	if got := completeMFA(t, r, email, map[string]any{"totp": code}); got != 400 {
		t.Fatalf("login replay accepted: %d", got)
	}
	replay := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": code}, session)
	if replay.Code != 400 || !strings.Contains(replay.Body.String(), "已经用过") {
		t.Fatalf("in-session replay = %d %s, want 400 reused", replay.Code, replay.Body.String())
	}
	// A code from the previous step (still inside the skew window) is also spent.
	earlier := testTOTP(secret, deps.Clock().Add(-30*time.Second))
	if got := completeMFA(t, r, email, map[string]any{"totp": earlier}); got != 400 {
		t.Fatalf("older step accepted after a newer one: %d", got)
	}
	if rr := call(t, r, http.MethodPost, "/api/me/mfa/totp/recovery", map[string]any{"code": nextTOTP(deps, secret)}, session); rr.Code != 200 {
		t.Fatalf("next step rejected: %d %s", rr.Code, rr.Body.String())
	}
}

func TestRecoveryCodeFormatAndNormalization(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "recovery-format@example.com"
	session := setupUser(t, r, email, "Format Team")
	_, codes := enrollTOTP(t, deps, r, session, nil)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d", on.Code)
	}
	format := regexp.MustCompile(`^[A-Z2-7]{5}-[A-Z2-7]{5}$`)
	for _, c := range codes {
		if !format.MatchString(c) {
			t.Fatalf("recovery code %q is not XXXXX-XXXXX base32", c)
		}
	}
	typed := " " + strings.ToLower(strings.ReplaceAll(codes[0], "-", "")) + " "
	if got := completeMFA(t, r, email, map[string]any{"recoveryCode": typed}); got != 200 {
		t.Fatalf("lower-case code without separator rejected: %d", got)
	}
	spaced := codes[1][:3] + " " + codes[1][3:]
	if got := completeMFA(t, r, email, map[string]any{"recoveryCode": spaced}); got != 200 {
		t.Fatalf("code with extra spaces rejected: %d", got)
	}

	// Codes issued before this change keep working as they were issued.
	uid := userID(t, deps, email)
	addOld := func(id, preimage string) {
		h := sha256.Sum256([]byte(preimage))
		if _, err := deps.DB.Exec(`INSERT INTO user_recovery_codes(id,user_id,code_hash,created_at) VALUES(?,?,?,'2026-01-01')`, id, uid, hex.EncodeToString(h[:])); err != nil {
			t.Fatal(err)
		}
	}
	addOld("old-go", "A-B_-CD9E")
	addOld("old-go-plain", "WXYZ-2345")
	addOld("old-node", "abcde12345")
	for _, input := range []string{"a-b_-cd9e", "wxyz2345", "ABCDE-12345"} {
		if got := completeMFA(t, r, email, map[string]any{"recoveryCode": input}); got != 200 {
			t.Fatalf("pre-existing code %q rejected: %d", input, got)
		}
	}
}

func TestLoginEmailCodeFailuresCountAgainstTicket(t *testing.T) {
	deps := testDeps(t)
	var sent string
	deps.SendTransactionalEmail = func(_ context.Context, _, _, _, text string) error { sent = text; return nil }
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	const email = "ticket-email@example.com"
	session := setupUser(t, r, email, "Ticket Email")
	secret, _ := enrollTOTP(t, deps, r, session, nil)
	enableEmailMFA(t, deps, r, session, &sent)
	if on := call(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session); on.Code != 200 {
		t.Fatalf("enable 2FA: %d", on.Code)
	}
	ticket := mfaLoginTicket(t, r, email)
	for i := 0; i < 3; i++ {
		if rr := call(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": ticket, "totp": "000000"}, ""); rr.Code != 400 {
			t.Fatalf("wrong totp %d: %d", i+1, rr.Code)
		}
	}
	later := deps.Clock().Add(2 * time.Minute)
	deps.Clock = func() time.Time { return later }
	if rr := call(t, r, http.MethodPost, "/api/auth/mfa/email/send", map[string]any{"ticket": ticket}, ""); rr.Code != 200 {
		t.Fatalf("send login email: %d %s", rr.Code, rr.Body.String())
	}
	for i := 0; i < 2; i++ {
		if rr := call(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": ticket, "emailCode": wrongEmailCode(extractEmailCode(sent))}, ""); rr.Code != 400 {
			t.Fatalf("wrong email code %d: %d", i+1, rr.Code)
		}
	}
	// 3 TOTP + 2 email failures reach the ticket's cap of 5.
	if rr := call(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": ticket, "totp": nextTOTP(deps, secret)}, ""); rr.Code != 400 || !strings.Contains(rr.Body.String(), "ticket") {
		t.Fatalf("ticket still usable after 5 mixed failures: %d %s", rr.Code, rr.Body.String())
	}
}

func TestChangePasswordCurrentPasswordAttemptsAreCapped(t *testing.T) {
	deps := testDeps(t)
	r := chi.NewRouter()
	identity.RegisterRoutes(r, deps)
	session := setupUser(t, r, "pw-cap@example.com", "PW Cap")
	for i := 0; i < 5; i++ {
		if rr := call(t, r, http.MethodPost, "/api/me/password", map[string]any{"currentPassword": "wrong-password", "newPassword": "new-password-456"}, session); rr.Code != 400 {
			t.Fatalf("wrong current password %d: %d %s", i+1, rr.Code, rr.Body.String())
		}
	}
	if rr := call(t, r, http.MethodPost, "/api/me/password", map[string]any{"currentPassword": mfaTestPassword, "newPassword": "new-password-456"}, session); rr.Code != 429 {
		t.Fatalf("6th current-password attempt = %d %s, want 429", rr.Code, rr.Body.String())
	}
}
