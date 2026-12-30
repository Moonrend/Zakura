package identity

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"database/sql"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"golang.org/x/crypto/bcrypt"
	"golang.org/x/crypto/scrypt"
)

const maxMFALoginTicketAttempts = 5

// recoveryCodeCount must stay in sync with migrations.migrateRecoveryCodes,
// which tells Go-issued sets (10 codes) from legacy Node sets (8) apart.
const recoveryCodeCount = 10

func (s *Service) verifyUserPassword(ctx context.Context, userID, password string) bool {
	if password == "" {
		return false
	}
	var account models.User
	if err := s.gdb(ctx).Select("password_hash").Where("id = ? AND status = 'active'", userID).Take(&account).Error; err != nil {
		return false
	}
	hash := derefString(account.PasswordHash)
	if hash == "" {
		return false
	}
	return bcrypt.CompareHashAndPassword([]byte(hash), []byte(password)) == nil
}

func (s *Service) recordMFATicketFailure(ctx context.Context, tokenID string) error {
	var exhaustedErr error
	txErr := appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
		query := `SELECT meta_json, consumed_at, expires_at FROM auth_tokens WHERE id = ?`
		if s.deps.Dialect == "postgres" {
			query += ` FOR UPDATE`
		}
		var metaRaw, expiresAt string
		var consumedAt sql.NullString
		if err := tx.QueryRowContext(ctx, s.q(query), tokenID).Scan(&metaRaw, &consumedAt, &expiresAt); err != nil {
			return nil
		}
		nowStr := s.now()
		if consumedAt.Valid || expiresAt <= nowStr {
			exhaustedErr = errors.New("invalid or expired ticket")
			return nil
		}
		meta := decodeObject(metaRaw)
		attempts := intAny(meta["mfaAttempts"]) + 1
		meta["mfaAttempts"] = attempts
		if attempts >= maxMFALoginTicketAttempts {
			if _, err := tx.ExecContext(ctx, s.q(`UPDATE auth_tokens SET consumed_at=?, meta_json=? WHERE id=? AND consumed_at IS NULL`), nowStr, encodeJSON(meta), tokenID); err != nil {
				return err
			}
			exhaustedErr = errors.New("too many failed MFA attempts")
			return nil
		}
		if _, err := tx.ExecContext(ctx, s.q(`UPDATE auth_tokens SET meta_json=? WHERE id=? AND consumed_at IS NULL`), encodeJSON(meta), tokenID); err != nil {
			return err
		}
		return nil
	})
	if txErr != nil {
		return txErr
	}
	return exhaustedErr
}

func (s *Service) myMFA(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	var account models.User
	var policyTenant models.Tenant
	_ = s.gdb(r.Context()).Select("totp_enabled_at,mfa_enabled,email_mfa_enabled_at").Where("id = ?", p.UserID).Take(&account).Error
	_ = s.gdb(r.Context()).Select("mfa_policy").Where("id = ?", p.TenantID).Take(&policyTenant).Error
	totpEnabled := account.TotpEnabledAt != nil
	emailEnabled := account.EmailMfaEnabledAt != nil
	policy := policyTenant.MfaPolicy
	methods := []string{}
	if totpEnabled {
		methods = append(methods, "totp")
	}
	var credentials []models.UserWebauthnCredential
	_ = s.gdb(r.Context()).Select("id,name,created_at").Where("user_id = ?", p.UserID).Order("created_at").Find(&credentials).Error
	items := []map[string]any{}
	for _, credential := range credentials {
		name := "Passkey"
		if credential.Name != nil {
			name = *credential.Name
		}
		items = append(items, map[string]any{"id": derefString(credential.ID), "name": name, "createdAt": credential.CreatedAt})
	}
	if len(items) > 0 {
		methods = append(methods, "webauthn")
	}
	if emailEnabled {
		methods = append(methods, "email")
	}
	var recoveryRemaining, recoveryTotal int64
	_ = s.gdb(r.Context()).Model(&models.UserRecoveryCode{}).Where("user_id = ? AND used_at IS NULL", p.UserID).Count(&recoveryRemaining).Error
	_ = s.gdb(r.Context()).Model(&models.UserRecoveryCode{}).Where("user_id = ?", p.UserID).Count(&recoveryTotal).Error
	if recoveryTotal == 0 {
		recoveryTotal = recoveryCodeCount
	}
	httpx.JSON(w, 200, map[string]any{"totp": totpEnabled, "webauthn": len(items) > 0, "email": emailEnabled, "enabled": account.MfaEnabled, "methods": methods, "credentials": items, "policy": policy, "required": policy == "all" || (policy == "admins" && (p.Role == "owner" || p.Role == "admin")), "totpEnabledAt": account.TotpEnabledAt, "emailMfaEnabledAt": account.EmailMfaEnabledAt, "recoveryRemaining": recoveryRemaining, "recoveryTotal": recoveryTotal})
}
func (s *Service) mfaDecision(ctx context.Context, userID, role string) (methods []string, enabled bool, required bool, err error) {
	var account models.User
	if err = s.gdb(ctx).Select("mfa_enabled,email_mfa_enabled_at,totp_enabled_at").Where("id = ?", userID).Take(&account).Error; err != nil {
		return nil, false, false, err
	}
	enabled = account.MfaEnabled
	methods = []string{}
	if account.TotpEnabledAt != nil {
		methods = append(methods, "totp", "recovery")
	}
	if account.EmailMfaEnabledAt != nil {
		methods = append(methods, "email")
	}
	var passkeys int64
	if err = s.gdb(ctx).Model(&models.UserWebauthnCredential{}).Where("user_id = ?", userID).Count(&passkeys).Error; err != nil {
		return nil, false, false, err
	}
	if passkeys > 0 {
		methods = append(methods, "webauthn")
	}
	var requiredCount int64
	if err = s.gdb(ctx).Table("tenant_memberships AS m").
		Joins("JOIN tenants t ON t.id = m.tenant_id").
		Where("m.user_id = ? AND m.status = 'active' AND (t.mfa_policy = 'all' OR (t.mfa_policy = 'admins' AND m.role IN ('owner','admin')))", userID).
		Count(&requiredCount).Error; err != nil {
		return nil, false, false, err
	}
	return methods, enabled, requiredCount > 0, nil
}
func methodsIncludes(methods []string, name string) bool {
	for _, method := range methods {
		if method == name {
			return true
		}
	}
	return false
}
func (s *Service) setMFAEnabled(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	var b struct {
		Enabled         bool   `json:"enabled"`
		TOTP            string `json:"totp"`
		RecoveryCode    string `json:"recoveryCode"`
		EmailCode       string `json:"emailCode"`
		Password        string `json:"password"`
		CurrentPassword string `json:"currentPassword"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	methods, _, required, err := s.mfaDecision(r.Context(), p.UserID, p.Role)
	if err != nil {
		httpx.Error(w, 404, "not found")
		return
	}
	if b.Enabled {
		if len(methods) == 0 {
			httpx.Error(w, 409, "请先设置至少一种验证方式")
			return
		}
		_ = s.gdb(r.Context()).Model(&models.User{}).Where("id = ?", p.UserID).Updates(map[string]any{"mfa_enabled": true, "updated_at": s.now()}).Error
		_ = s.Audit(r.Context(), p.TenantID, "auth.mfa_enabled", p.UserID, "user", p.UserID, nil)
		httpx.JSON(w, 200, map[string]any{"enabled": true})
		return
	}
	if required {
		httpx.Error(w, 409, "team policy requires MFA")
		return
	}
	if err := s.verifyReauth(r.Context(), p.UserID, methods, reauthProof{TOTP: b.TOTP, RecoveryCode: b.RecoveryCode, EmailCode: b.EmailCode, Password: firstText(b.CurrentPassword, b.Password)}); err != nil {
		writeReauthError(w, err)
		return
	}
	_ = s.gdb(r.Context()).Model(&models.User{}).Where("id = ?", p.UserID).Updates(map[string]any{"mfa_enabled": false, "updated_at": s.now()}).Error
	_ = s.Audit(r.Context(), p.TenantID, "auth.mfa_disabled", p.UserID, "user", p.UserID, nil)
	httpx.JSON(w, 200, map[string]any{"enabled": false})
}
func (s *Service) startMyTOTP(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	// Replacing an enabled authenticator needs the current one (or a recovery
	// code), the same proof as disabling it. First enrollment needs none.
	if s.totpEnabled(r.Context(), p.UserID) {
		var b struct {
			Code         string `json:"code"`
			TOTP         string `json:"totp"`
			RecoveryCode string `json:"recoveryCode"`
		}
		if r.Body != nil {
			_ = httpx.DecodeJSON(r, &b)
		}
		if err := s.verifyReauth(r.Context(), p.UserID, []string{"totp"}, reauthProof{TOTP: firstText(b.Code, b.TOTP), RecoveryCode: b.RecoveryCode}); err != nil {
			writeReauthError(w, err)
			return
		}
	}
	s.startTOTPFor(w, r, p.UserID)
}
func (s *Service) totpEnabled(ctx context.Context, userID string) bool {
	var account models.User
	if s.gdb(ctx).Select("totp_enabled_at").Where("id = ?", userID).Take(&account).Error == nil && account.TotpEnabledAt != nil {
		return true
	}
	var legacy int64
	_ = s.gdb(ctx).Model(&models.UserTotp{}).Where("user_id = ? AND enabled_at IS NOT NULL", userID).Count(&legacy).Error
	return legacy > 0
}
func (s *Service) startTOTPFor(w http.ResponseWriter, r *http.Request, userID string) {
	var account models.User
	if s.gdb(r.Context()).Select("email").Where("id = ? AND status = 'active'", userID).Take(&account).Error != nil {
		httpx.Error(w, 404, "not found")
		return
	}
	email := account.Email
	secretBytes := make([]byte, 20)
	if _, err := rand.Read(secretBytes); err != nil {
		httpx.Error(w, 500, "random source unavailable")
		return
	}
	secret := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secretBytes)
	secretJSON, _ := json.Marshal(secret)
	enc, err := seal(s.deps.Secret, secretJSON)
	if err != nil {
		httpx.Error(w, 500, "secret encryption failed")
		return
	}
	err = s.gdb(r.Context()).Model(&models.User{}).Where("id = ?", userID).Updates(map[string]any{"totp_pending_secret": enc, "updated_at": s.now()}).Error
	if err != nil {
		httpx.Error(w, 500, "update failed")
		return
	}
	// The pending secret lives only in users.totp_pending_secret; user_totp
	// keeps the current secret working until enableTOTP confirms the new one.
	uri := "otpauth://totp/" + url.PathEscape("Zakura:"+email) + "?issuer=Zakura&algorithm=SHA1&digits=6&period=30&secret=" + url.QueryEscape(secret)
	httpx.JSON(w, 200, map[string]any{"secret": secret, "otpauthUrl": uri})
}
func (s *Service) cancelMyTOTP(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	_ = s.gdb(r.Context()).Model(&models.User{}).Where("id = ?", p.UserID).Updates(map[string]any{"totp_pending_secret": nil, "updated_at": s.now()}).Error
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (s *Service) enableMyTOTP(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	var b struct {
		Code string `json:"code"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "code required")
		return
	}
	codes, err := s.enableTOTP(r.Context(), p.UserID, b.Code)
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	_ = s.Audit(r.Context(), p.TenantID, "mfa.totp_enable", p.UserID, "user", p.UserID, nil)
	httpx.JSON(w, 200, map[string]any{"recoveryCodes": codes})
}
func (s *Service) enableTOTP(ctx context.Context, userID, code string) ([]string, error) {
	var pendingUser models.User
	if err := s.gdb(ctx).Select("totp_pending_secret").Where("id = ?", userID).Take(&pendingUser).Error; err != nil {
		return nil, errors.New("TOTP setup not started")
	}
	enc := derefString(pendingUser.TotpPendingSecret)
	if enc == "" {
		return nil, errors.New("TOTP setup not started")
	}
	plain, err := open(s.deps.Secret, enc)
	if err != nil {
		return nil, errors.New("invalid pending secret")
	}
	step, ok := totpStep(string(plain), code, s.deps.Clock())
	if !ok {
		return nil, errors.New("invalid code")
	}
	codes, hashes := newRecoveryCodes()
	now := s.now()
	err = appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
		// Compare-and-swap on the pending secret so a concurrent restart of
		// setup cannot be confirmed with a code from the superseded secret.
		// The confirming code's step counts as used, so it can't sign in again.
		res, e := tx.ExecContext(ctx, s.q(`UPDATE users SET totp_secret=?,totp_pending_secret=NULL,totp_enabled_at=?,totp_last_step=?,recovery_codes_json='[]',updated_at=? WHERE id=? AND totp_pending_secret=?`), enc, now, step, now, userID, enc)
		if e != nil {
			return e
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return errors.New("TOTP setup not started")
		}
		if _, e := tx.ExecContext(ctx, s.q(`INSERT INTO user_totp(user_id,secret_enc,enabled_at,created_at) VALUES(?,?,?,?) ON CONFLICT(user_id) DO UPDATE SET secret_enc=excluded.secret_enc,enabled_at=excluded.enabled_at`), userID, enc, now, now); e != nil {
			return e
		}
		return s.replaceRecoveryCodes(ctx, tx, userID, hashes, now)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// user_recovery_codes is the only store for recovery codes: issuing replaces
// every row, using one sets used_at, and the remaining count reads used_at.
func (s *Service) replaceRecoveryCodes(ctx context.Context, tx *sql.Tx, userID string, hashes []string, now string) error {
	if _, e := tx.ExecContext(ctx, s.q(`DELETE FROM user_recovery_codes WHERE user_id=?`), userID); e != nil {
		return e
	}
	for _, hash := range hashes {
		if _, e := tx.ExecContext(ctx, s.q(`INSERT INTO user_recovery_codes(id,user_id,code_hash,created_at) VALUES(?,?,?,?)`), s.deps.NewID(), userID, hash, now); e != nil {
			return e
		}
	}
	return nil
}
func (s *Service) disableMyTOTP(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	var b struct {
		Code         string `json:"code"`
		RecoveryCode string `json:"recoveryCode"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "verification required")
		return
	}
	var required int64
	_ = s.gdb(r.Context()).Table("tenant_memberships AS m").
		Joins("JOIN tenants t ON t.id = m.tenant_id").
		Where("m.user_id = ? AND m.status = 'active' AND (t.mfa_policy = 'all' OR (t.mfa_policy = 'admins' AND m.role IN ('owner','admin')))", p.UserID).
		Count(&required).Error
	if required > 0 {
		httpx.Error(w, 409, "team policy requires MFA")
		return
	}
	if err := s.verifyReauth(r.Context(), p.UserID, []string{"totp"}, reauthProof{TOTP: b.Code, RecoveryCode: b.RecoveryCode}); err != nil {
		writeReauthError(w, err)
		return
	}
	_ = s.gdb(r.Context()).Model(&models.User{}).Where("id = ?", p.UserID).Updates(map[string]any{"totp_secret": nil, "totp_pending_secret": nil, "totp_enabled_at": nil, "recovery_codes_json": "[]", "updated_at": s.now()}).Error
	_ = s.gdb(r.Context()).Where("user_id = ?", p.UserID).Delete(&models.UserTotp{}).Error
	_ = s.gdb(r.Context()).Where("user_id = ?", p.UserID).Delete(&models.UserRecoveryCode{}).Error
	httpx.JSON(w, 200, map[string]any{"ok": true})
}
func (s *Service) rotateRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	p, _ := httpx.PrincipalFrom(r.Context())
	if p.APIKey || p.OAuth {
		httpx.Error(w, 403, "Interactive session required")
		return
	}
	var b struct {
		Code string `json:"code"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid code")
		return
	}
	if err := s.verifyReauth(r.Context(), p.UserID, []string{"totp"}, reauthProof{TOTP: b.Code}); err != nil {
		writeReauthError(w, err)
		return
	}
	codes, hashes := newRecoveryCodes()
	now := s.now()
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		if _, e := tx.ExecContext(r.Context(), s.q(`UPDATE users SET recovery_codes_json='[]',updated_at=? WHERE id=?`), now, p.UserID); e != nil {
			return e
		}
		return s.replaceRecoveryCodes(r.Context(), tx, p.UserID, hashes, now)
	})
	if err != nil {
		httpx.Error(w, 500, "recovery code update failed")
		return
	}
	httpx.JSON(w, 200, map[string]any{"recoveryCodes": codes})
}

type authTicket struct{ ID, UserID, Kind, TenantID, Role string }

func (s *Service) loadTicket(ctx context.Context, raw, kind string) (authTicket, error) {
	h := sha256.Sum256([]byte(raw))
	var t authTicket
	var token models.AuthToken
	err := s.gdb(ctx).Where("token_hash = ? AND kind = ? AND consumed_at IS NULL AND expires_at > ?", hex.EncodeToString(h[:]), kind, s.now()).Take(&token).Error
	if err != nil {
		return t, errors.New("invalid or expired ticket")
	}
	t.ID, t.UserID, t.Kind = derefString(token.ID), derefString(token.UserID), token.Kind
	meta := decodeObject(token.MetaJSON)
	t.TenantID, _ = meta["tenantId"].(string)
	t.Role, _ = meta["role"].(string)
	if t.TenantID == "" || t.Role == "" {
		return t, errors.New("invalid ticket metadata")
	}
	return t, nil
}
func (s *Service) consumeTicket(ctx context.Context, id string) error {
	res := s.gdb(ctx).Model(&models.AuthToken{}).Where("id = ? AND consumed_at IS NULL AND expires_at > ?", id, s.now()).Update("consumed_at", s.now())
	if res.Error != nil {
		return res.Error
	}
	if res.RowsAffected != 1 {
		return errors.New("ticket already used")
	}
	return nil
}
func (s *Service) completeMFALogin(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Ticket       string          `json:"ticket"`
		Code         string          `json:"code"`
		TOTP         string          `json:"totp"`
		RecoveryCode string          `json:"recoveryCode"`
		EmailCode    string          `json:"emailCode"`
		WebAuthn     json.RawMessage `json:"webauthn"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	t, err := s.loadTicket(r.Context(), b.Ticket, "mfa_login")
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	code := b.TOTP
	if code == "" {
		code = b.Code
	}
	if b.EmailCode != "" {
		var account models.User
		if err = s.gdb(r.Context()).Select("email_mfa_enabled_at").Where("id = ? AND status = 'active'", t.UserID).Take(&account).Error; err != nil || account.EmailMfaEnabledAt == nil {
			httpx.Error(w, 400, "email MFA is not enabled")
			return
		}
		err = s.limitSecondFactor(r.Context(), "login", t.UserID, func() error {
			return s.verifyEmailCodeMeta(r.Context(), t.ID, nil, "emailCodeHash", "emailCodeExpiresAt", b.EmailCode)
		})
		// Email guesses share the ticket's attempt cap with TOTP and passkeys.
		if err != nil && !errors.Is(err, errSecondFactorLimited) {
			if capErr := s.recordMFATicketFailure(r.Context(), t.ID); capErr != nil && err.Error() != "too many incorrect attempts" {
				err = capErr
			}
		}
	} else if len(b.WebAuthn) > 0 {
		err = s.verifyWebAuthnLogin(r.Context(), t.UserID, b.Ticket, b.WebAuthn)
		if err != nil {
			if capErr := s.recordMFATicketFailure(r.Context(), t.ID); capErr != nil {
				err = capErr
			}
		}
	} else {
		err = s.limitSecondFactor(r.Context(), "login", t.UserID, func() error {
			return s.verifySecondFactor(r.Context(), t.UserID, code, b.RecoveryCode)
		})
		if err != nil && !errors.Is(err, errSecondFactorLimited) {
			if capErr := s.recordMFATicketFailure(r.Context(), t.ID); capErr != nil {
				err = capErr
			}
		}
	}
	if err != nil {
		writeReauthError(w, err)
		return
	}
	if err = s.consumeTicket(r.Context(), t.ID); err != nil {
		httpx.Error(w, 409, err.Error())
		return
	}
	res, err := s.sessionForTicket(r.Context(), t, s.requestIP(r), r.UserAgent())
	if err != nil {
		httpx.Error(w, 500, "session issue failed: "+err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"session": res.Session, "user": res.User, "tenant": res.Tenant, "role": res.Role})
}
func (s *Service) startTicketTOTP(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Ticket string `json:"ticket"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "ticket required")
		return
	}
	t, err := s.loadTicket(r.Context(), b.Ticket, "mfa_enrollment")
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	// Enrollment tickets are for accounts without a factor; they must not
	// replace an authenticator enabled after the ticket was issued.
	if s.totpEnabled(r.Context(), t.UserID) {
		httpx.Error(w, 409, "TOTP already enabled")
		return
	}
	s.startTOTPFor(w, r, t.UserID)
}
func (s *Service) completeTicketTOTP(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Ticket string `json:"ticket"`
		Code   string `json:"code"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	t, err := s.loadTicket(r.Context(), b.Ticket, "mfa_enrollment")
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	if s.totpEnabled(r.Context(), t.UserID) {
		httpx.Error(w, 409, "TOTP already enabled")
		return
	}
	codes, err := s.enableTOTP(r.Context(), t.UserID, b.Code)
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	if err = s.consumeTicket(r.Context(), t.ID); err != nil {
		httpx.Error(w, 409, err.Error())
		return
	}
	res, err := s.sessionForTicket(r.Context(), t, s.requestIP(r), r.UserAgent())
	if err != nil {
		httpx.Error(w, 500, "session issue failed: "+err.Error())
		return
	}
	httpx.JSON(w, 200, map[string]any{"session": res.Session, "user": res.User, "tenant": res.Tenant, "role": res.Role, "recoveryCodes": codes})
}
func (s *Service) sessionForTicket(ctx context.Context, t authTicket, ip, ua string) (LoginResult, error) {
	var u User
	var tenant Tenant
	var dbUser models.User
	if err := s.gdb(ctx).Where("id = ? AND status = 'active'", t.UserID).Take(&dbUser).Error; err != nil {
		return LoginResult{}, err
	}
	u.ID, u.Email, u.IsPlatformAdmin = derefString(dbUser.ID), dbUser.Email, dbUser.IsPlatformAdmin
	u.Name = derefString(dbUser.Name)
	var dbTenant models.Tenant
	if err := s.gdb(ctx).Where("id = ? AND status = 'active'", t.TenantID).Take(&dbTenant).Error; err != nil {
		return LoginResult{}, err
	}
	tenant = Tenant{ID: derefString(dbTenant.ID), Slug: dbTenant.Slug, Name: dbTenant.Name, IsDefault: dbTenant.IsDefault, OnboardingCompleted: dbTenant.OnboardingCompleted}
	token, err := s.issueSession(ctx, u, tenant, t.Role, ip, ua)
	if err == nil {
		s.recordLoginUsage(ctx, tenant.ID, u.ID, "mfa")
	}
	return LoginResult{Session: token, User: u, Tenant: tenant, Role: t.Role}, err
}
func (s *Service) verifySecondFactor(ctx context.Context, userID, code, recovery string) error {
	var account models.User
	if err := s.gdb(ctx).Select("totp_secret").Where("id = ?", userID).Take(&account).Error; err != nil {
		return errors.New("user not found")
	}
	enc := derefString(account.TotpSecret)
	if enc == "" {
		var totp models.UserTotp
		if s.gdb(ctx).Select("secret_enc").Where("user_id = ? AND enabled_at IS NOT NULL", userID).Take(&totp).Error == nil {
			enc = totp.SecretEnc
		}
	}
	if code != "" && enc != "" {
		plain, err := open(s.deps.Secret, enc)
		if step, ok := totpStep(string(plain), code, s.deps.Clock()); err == nil && ok {
			// Each time step is accepted once: the conditional UPDATE lets only
			// one request claim it, and earlier steps stay rejected.
			res, e := s.deps.DB.ExecContext(ctx, s.q(`UPDATE users SET totp_last_step=? WHERE id=? AND totp_last_step<?`), step, userID, step)
			if e != nil {
				return errors.New("verification temporarily unavailable")
			}
			if n, _ := res.RowsAffected(); n == 1 {
				return nil
			}
			return errTOTPReused
		}
	}
	if recovery != "" {
		// The conditional UPDATE is the single-use check: of two concurrent
		// requests with the same code only one can flip used_at.
		for _, hash := range recoveryCodeHashes(recovery) {
			res := s.gdb(ctx).Model(&models.UserRecoveryCode{}).Where("user_id = ? AND code_hash = ? AND used_at IS NULL", userID, hash).Update("used_at", s.now())
			if res.Error == nil && res.RowsAffected == 1 {
				return nil
			}
		}
	}
	return errors.New("invalid MFA code")
}

// recoveryCodeHashes returns the stored hash the input would have under each
// format ever issued: current base32 codes (hashed without separators), older
// Go codes (upper-cased XXXX-XXXX whose body may itself contain - or _), and
// legacy Node codes (lower-case hex digits).
func recoveryCodeHashes(recovery string) []string {
	var hashes []string
	add := func(v string) {
		h := sha256.Sum256([]byte(v))
		hashes = append(hashes, hex.EncodeToString(h[:]))
	}
	compact := strings.ToUpper(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return r
	}, recovery))
	if current := strings.ReplaceAll(compact, "-", ""); len(current) == 10 {
		add(current)
	}
	add(compact)
	if len(compact) == 8 {
		add(compact[:4] + "-" + compact[4:])
	}
	normalized := strings.ToLower(strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'f' || r >= 'A' && r <= 'F' || r >= '0' && r <= '9' {
			return r
		}
		return -1
	}, recovery))
	if len(normalized) >= 8 {
		add(normalized)
	}
	return hashes
}

// totpStep returns the 30-second time step whose code matches, allowing one
// step of clock skew either way.
func totpStep(secret, code string, now time.Time) (int64, bool) {
	code = strings.TrimSpace(code)
	if secret == "" || len(code) != 6 {
		return 0, false
	}
	for delta := -1; delta <= 1; delta++ {
		at := now.Add(time.Duration(delta) * 30 * time.Second)
		if subtleString(totpCode(secret, at), code) {
			return at.Unix() / 30, true
		}
	}
	return 0, false
}
func totpCode(secret string, t time.Time) string {
	key, _ := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(strings.ToUpper(secret))
	counter := uint64(t.Unix() / 30)
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], counter)
	mac := hmac.New(sha1.New, key)
	_, _ = mac.Write(msg[:])
	sum := mac.Sum(nil)
	offset := sum[len(sum)-1] & 0x0f
	value := (uint32(sum[offset])&0x7f)<<24 | (uint32(sum[offset+1])&0xff)<<16 | (uint32(sum[offset+2])&0xff)<<8 | (uint32(sum[offset+3]) & 0xff)
	return fmt.Sprintf("%06d", value%1_000_000)
}
func subtleString(a, b string) bool { return len(a) == len(b) && hmac.Equal([]byte(a), []byte(b)) }
func newRecoveryCodes() ([]string, []string) {
	codes := make([]string, recoveryCodeCount)
	hashes := make([]string, recoveryCodeCount)
	for i := range codes {
		// Base32 (A-Z, 2-7) has no separator characters and no 0/1, so input
		// can be normalized without collisions. 10 characters = 50 bits.
		raw := rand.Text()[:10]
		codes[i] = raw[:5] + "-" + raw[5:]
		h := sha256.Sum256([]byte(raw))
		hashes[i] = hex.EncodeToString(h[:])
	}
	return codes, hashes
}
func open(secret []byte, encoded string) ([]byte, error) {
	data, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || len(data) < 28 {
		return nil, errors.New("invalid encrypted value")
	}
	legacyKey, err := scrypt.Key(secret, []byte("zakura-v1"), 16384, 8, 1, 32)
	if err == nil {
		if block, e := aes.NewCipher(legacyKey); e == nil {
			if gcm, e := cipher.NewGCM(block); e == nil {
				nonce, tag, ciphertext := data[:12], data[12:28], data[28:]
				if plain, e := gcm.Open(nil, nonce, append(append([]byte{}, ciphertext...), tag...), nil); e == nil {
					var text string
					if json.Unmarshal(plain, &text) == nil {
						return []byte(text), nil
					}
					return plain, nil
				}
			}
		}
	}
	// Read ciphertext produced by early native-Go prereleases so upgrades do
	// not strand secrets written before the pinned scrypt format was restored.
	key := sha256.Sum256(secret)
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil || len(data) < gcm.NonceSize() {
		return nil, errors.New("invalid encrypted value")
	}
	return gcm.Open(nil, data[:gcm.NonceSize()], data[gcm.NonceSize():], nil)
}

var _ = strconv.Itoa
