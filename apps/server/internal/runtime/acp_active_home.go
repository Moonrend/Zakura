// SPDX-License-Identifier: AGPL-3.0-or-later
package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"gorm.io/gorm"
)

// No client-controlled paths and no credential material in the database. A
// candidate has no durable reader until an acknowledged sign-in publishes it.
type acpHomeRecord struct {
	ScopeHash        string
	DirectoryID      string
	CredentialDigest string
	ExpiresAt        int64
	Signature        string
}
type acpHomeBinding struct {
	record                                                  acpHomeRecord
	previous                                                string
	actor, tenant, space, profile, node, computer, instance string
	generation                                              int64
	candidate, native                                       bool
	setup                                                   acpSetup
	fs                                                      acpManagedFS
}

type acpFreshLoginKey struct{}

// A replacement installation can keep its node ID but not its predecessor's login.
func acpRunnerIncarnation(runner *runnerSession) string {
	if info := runner.info.Load(); info != nil {
		return info.incarnation
	}
	return ""
}

func acpHomeActor(ctx context.Context, sess Session) string {
	if p, ok := httpx.PrincipalFrom(ctx); ok {
		if p.APIKey && p.APIKeyID != "" {
			return "key:" + p.APIKeyID
		}
		if p.UserID != "" {
			return "user:" + p.UserID
		}
	}
	// Noninteractive jobs without a principal must not borrow a user's login.
	return "session:" + sess.ID
}
func acpHomeMAC(secret []byte, domain string, fields ...any) string {
	mac := hmac.New(sha256.New, secret)
	_, _ = mac.Write([]byte("acp-home-v1:" + domain + ":"))
	_ = json.NewEncoder(mac).Encode(fields)
	return hex.EncodeToString(mac.Sum(nil))
}
func (b *acpHomeBinding) signature() string {
	r := b.record
	return acpHomeMAC(b.fs.secret, "active", r.ScopeHash, r.DirectoryID, r.CredentialDigest, r.ExpiresAt)
}
func (b *acpHomeBinding) selectID(id string) {
	b.record.DirectoryID = id
	b.fs.home = "/workspace/.zakura/acp/" + b.profile + "/managed/" + id
	b.fs.scope = "v2:" + b.record.ScopeHash + ":" + id
}
func (b *acpHomeBinding) private(ctx context.Context, create bool) (bool, error) {
	method := "host.fs.checkHome"
	if create {
		method = "host.fs.reserveHome"
	}
	var ack struct {
		Private *bool
		Created bool
	}
	if err := b.fs.call(ctx, method, b.fs.params(b.fs.home), &ack); err != nil || ack.Private == nil || ack.Created != create {
		return false, b.fs.readFailure(acpManagedManifest)
	}
	return *ack.Private, nil
}
func (b *acpHomeBinding) reserve(ctx context.Context) error {
	var nonce [24]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return errors.New("cannot allocate ACP authentication directory")
	}
	b.selectID(hex.EncodeToString(nonce[:]))
	b.record.CredentialDigest, b.record.Signature, b.record.ExpiresAt = "", "", 0
	b.candidate = true
	ok, err := b.private(ctx, true)
	if err != nil {
		return err
	}
	if !ok {
		return b.fs.conflict(acpManagedManifest, "无法建立私有认证目录")
	}
	return nil
}

func (b *acpHomeBinding) credential(ctx context.Context) (string, error) {
	name := map[string]string{"codex": ".codex/auth.json", "grok": ".grok/auth.json", "pi": ".pi/agent/auth.json", "gemini-cli": ".gemini/oauth_creds.json", "kimi-code": ".kimi/credentials/kimi-code.json", "hermes": "auth.json", "opencode": ".local/share/opencode/auth.json", "claude-code": ".claude/.credentials.json"}[b.profile]
	if !b.native || name == "" {
		return "", nil
	}

	fs := b.fs
	insecure := false
	fs.insecureMode = &insecure
	data, ok, err := fs.read(ctx, name)
	if err != nil {
		return "", err
	}
	var object map[string]json.RawMessage
	if !ok || insecure || json.Unmarshal(data, &object) != nil || len(object) == 0 || b.profile == "codex" && !acpUnmanagedOAuthSafe("codex", name, data) {
		return "", fs.conflict(name, "尚未确认安全的登录文件")
	}
	return acpHomeMAC(fs.secret, "credential", fs.scope, acpManagedDigest(data)), nil
}

func (h *handler) lookupACPHome(ctx context.Context, runner *runnerSession, exec *resolvedExecution, setup acpSetup, actor string, force bool) (*acpHomeBinding, error) {
	if actor == "" || !acpProfileIDPattern.MatchString(setup.ID) || exec.spaceID == "" || exec.nodeID == "" || exec.computer.ID == "" {
		return nil, errors.New("invalid ACP home identity")
	}
	b := &acpHomeBinding{setup: setup, actor: actor, tenant: exec.computer.TenantID, space: exec.spaceID, profile: setup.ID, node: exec.nodeID, computer: exec.computer.ID}
	if exec.workspace != nil {
		b.instance, b.generation = exec.workspace.Target.InstanceID, exec.workspace.Target.Generation
	}
	mode := setup.SetupMode
	if setup.ModelProvider == "zakura" {
		mode = "zakura"
	}
	b.native = mode == "oauth" || mode == "self"
	b.fs = acpManagedFS{profile: b.profile, space: b.space, secret: h.deps.Secret, call: h.executionRemote(runner, exec).callAny}
	if err := b.fs.verifyCapabilities(ctx); err != nil {
		return nil, err
	}
	if !b.fs.privateHome || !b.fs.privateCreate {
		return nil, errACPPrivateCreateRequired
	}
	b.fs.capabilitiesVerified = true
	if !b.native {
		mode += ":" + acpHomeMAC(h.deps.Secret, "projection", setup.Managed, setup.Env, setup.PinnedVersion)
	}
	scope := acpHomeMAC(h.deps.Secret, "scope", b.tenant, b.space, b.actor, b.node, acpRunnerIncarnation(runner), b.computer, b.instance, b.generation, b.profile, mode)
	b.record.ScopeHash = scope
	row := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind("SELECT directory_id,credential_digest,expires_at,signature FROM acp_active_homes WHERE scope_hash=?"), scope)
	err := row.Scan(&b.record.DirectoryID, &b.record.CredentialDigest, &b.record.ExpiresAt, &b.record.Signature)
	b.candidate = true
	if errors.Is(err, sql.ErrNoRows) {
		return b, nil
	}
	if err != nil {
		return nil, errors.New("cannot load ACP login state")
	}
	b.previous = b.record.DirectoryID
	if force {
		return b, nil
	}
	decoded, err := hex.DecodeString(b.previous)
	if err != nil || len(decoded) != 24 || !hmac.Equal([]byte(b.signature()), []byte(b.record.Signature)) {
		return b, nil
	}
	b.selectID(b.previous)
	private, err := b.private(ctx, false)
	if err != nil {
		return nil, err
	}
	if !private {
		return b, nil
	}
	digest, err := b.credential(ctx)
	if err != nil && !errors.Is(err, errACPManagedConflict) {
		return nil, err
	}
	if err != nil || !hmac.Equal([]byte(digest), []byte(b.record.CredentialDigest)) {
		return b, nil
	}
	b.candidate = false
	return b, nil
}

// Serialize on the original writer token, not on a client supplied directory.
// Updating the lease row also prevents a concurrent expiry takeover on Postgres.
func (b *acpHomeBinding) publish(tx *gorm.DB, token string, now time.Time) error {
	if !b.candidate || b.record.DirectoryID == b.previous || len(b.record.DirectoryID) != 48 {
		return errACPAuthLockLost
	}
	locked := tx.Exec(`UPDATE acp_profile_auth_locks SET updated_at=? WHERE tenant_id=? AND space_id=? AND profile_id=? AND token=? AND expires_at>? AND node_id=? AND computer_id=? AND workspace_instance_id=? AND workspace_generation=?`, now.UnixMilli(), b.tenant, b.space, b.profile, token, now.UnixMilli(), b.node, b.computer, b.instance, b.generation)
	if locked.Error != nil || locked.RowsAffected != 1 {
		return errACPAuthLockLost
	}
	r := b.record
	sig := b.signature()
	var saved *gorm.DB
	if b.previous == "" {
		saved = tx.Exec(`INSERT INTO acp_active_homes(scope_hash,directory_id,credential_digest,expires_at,signature) VALUES(?,?,?,?,?) ON CONFLICT(scope_hash) DO NOTHING`, r.ScopeHash, r.DirectoryID, r.CredentialDigest, r.ExpiresAt, sig)
	} else {
		saved = tx.Exec(`UPDATE acp_active_homes SET directory_id=?,credential_digest=?,expires_at=?,signature=? WHERE scope_hash=? AND directory_id=?`, r.DirectoryID, r.CredentialDigest, r.ExpiresAt, sig, r.ScopeHash, b.previous)
	}
	if saved.Error != nil || saved.RowsAffected != 1 {
		return errACPAuthLockLost
	}
	return nil
}

func (b *acpHomeBinding) verify(ctx context.Context) error {
	ok, err := b.private(ctx, false)
	if err != nil {
		return err
	}
	if !ok {
		return b.fs.conflict(acpManagedManifest, "目录权限异常")
	}
	fs := b.fs
	fs.requireReceipt, fs.preflight = true, true
	return fs.reconcile(ctx, b.setup, nil)
}
func (h *handler) confirmACPHome(ctx context.Context, b *acpHomeBinding, token string) error {
	if b == nil || !b.candidate {
		return nil
	}
	if strings.HasPrefix(b.actor, "session:") && b.native {
		return errors.New("ACP login requires an authenticated user")
	}
	digest, err := b.credential(ctx)
	if err != nil {
		return err
	}
	if err = b.verify(ctx); err != nil {
		return err
	}
	copyBinding := *b
	copyBinding.record.CredentialDigest = digest
	return h.deps.Gorm.WithContext(ctx).Transaction(func(tx *gorm.DB) error { return copyBinding.publish(tx, token, h.store.now()) })
}

// A published HOME is never an authenticate RPC destination. Reconnect through
// the supervisor so a rejected or expired login keeps its previous pointer.
func (h *handler) protocolLoginTarget(ctx context.Context, live *acpLiveRuntime, method string) (*acpLiveRuntime, bool, error) {
	b := live.homeBinding
	if b == nil {
		return live, false, nil
	}
	actor, ok := httpx.PrincipalFrom(ctx)
	if !ok || b.actor != acpHomeActor(ctx, Session{ID: live.sid}) || !b.native {
		return nil, false, errACPManagedConflict
	}
	if !b.candidate || live.homePublished.Load() {
		if signed := live.accountSignedIn(); signed != nil && *signed {
			return live, true, nil
		}
	}
	if err := live.checkAuthMethod(method); err != nil {
		return nil, false, err
	}
	if b.candidate && !live.homeAttempted.Load() {
		return live, false, nil
	}
	next, err := h.reconnectACP(context.WithValue(ctx, acpFreshLoginKey{}, true), actor, live.agentID, live.sid)
	if err != nil {
		return nil, false, err
	}
	if next.homeBinding == nil || next.homeBinding.actor != b.actor || next.homeBinding.record.ScopeHash != b.record.ScopeHash || !next.homeBinding.candidate {
		return nil, false, errACPManagedConflict
	}
	return next, false, nil
}
func (h *handler) publishProtocolHome(ctx context.Context, live *acpLiveRuntime, token string) error {
	b := live.homeBinding
	if b == nil {
		return nil
	}
	if ctx.Err() != nil || b.actor != acpHomeActor(ctx, Session{ID: live.sid}) || h.validateACPTerminalAuthPrincipal(ctx, b.actor, b.tenant, b.space, live.agentID) != nil {
		return errACPAuthLockLost
	}
	profile, err := h.acpProfile(ctx, b.tenant, live.agentID, b.profile)
	if err != nil || acpProfileFingerprint(profile) != live.launchFingerprint {
		return errACPAuthLockLost
	}
	if err = h.confirmACPHome(ctx, b, token); err != nil {
		return err
	}
	live.homePublished.Store(true)
	return nil
}
