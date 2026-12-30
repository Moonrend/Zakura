package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/Moonrend/Zakura/apps/agent/bootstrap"
	protocol "github.com/Moonrend/Zakura/apps/agent/workspace"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

var errInstallationWaiting = errors.New("complete administrator setup before enrolling the Compose node")
var errInstallationRevoked = errors.New("node installation has been revoked or its identity changed")

func (h *handler) registerNodeInstallation() error {
	directory := strings.TrimSpace(os.Getenv("ZAKURA_NODE_BOOTSTRAP_DIR"))
	if directory == "" {
		return nil
	}
	installation, err := bootstrap.Initialize(h.deps.RunContext(), directory)
	if err != nil {
		return err
	}
	h.nodeInstallation = &installation
	return nil
}

func (h *handler) enrollComposeNode(w http.ResponseWriter, r *http.Request) {
	installation := h.nodeInstallation
	if installation == nil {
		httpx.Error(w, http.StatusNotFound, "node bootstrap is disabled")
		return
	}
	token, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !h.runnerIdentity(r, "installation", installation.ID) || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 || !bearer || len(token) > 256 || subtle.ConstantTimeCompare([]byte(token), []byte(installation.Secret)) != 1 {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	var request bootstrap.Request
	if httpx.DecodeJSON(r, &request) != nil || request.InstallationID != installation.ID || !protocol.ValidIdentity(request.NodeIncarnation) {
		httpx.Error(w, http.StatusBadRequest, "invalid node enrollment identity")
		return
	}
	credential, err := h.provisionComposeNode(r.Context(), *installation, request.NodeIncarnation)
	if errors.Is(err, errInstallationWaiting) {
		installFailure(w, http.StatusConflict, "node_installation_waiting", err.Error())
		return
	}
	if errors.Is(err, errInstallationRevoked) {
		installFailure(w, http.StatusForbidden, "node_installation_revoked", err.Error())
		return
	}
	if err != nil {
		installFailure(w, http.StatusInternalServerError, "node_enrollment_failed", "node enrollment failed")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	httpx.JSON(w, http.StatusOK, credential)
}

// Compose credentials never enter the manual-install token cache or UI. Manual
// enrollment tokens enter the cache only when their node is created; presenting
// a node credential must never restore installation material after enrollment.
func (h *handler) cacheRuntimeNodeToken(ctx context.Context, nodeID, token string) (string, error) {
	var installationID, incarnation string
	var revoked bool
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT id,node_incarnation,revoked FROM node_installations WHERE node_id=?`), nodeID).Scan(&installationID, &incarnation, &revoked)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	runnerTokenCache.Delete(nodeID)
	if err != nil {
		return "", err
	}
	if revoked || h.nodeInstallation == nil || h.nodeInstallation.ID != installationID || incarnation == "" {
		return "", errInstallationRevoked
	}
	return incarnation, nil
}

func installationToken(secret []byte, installation, node, incarnation, nonce string) string {
	h := hmac.New(sha256.New, secret)
	raw, _ := json.Marshal([]string{"compose-node-token-v1", installation, node, incarnation, nonce})
	_, _ = h.Write(raw)
	return "rnr_" + base64.RawURLEncoding.EncodeToString(h.Sum(nil))
}

func (h *handler) provisionComposeNode(ctx context.Context, installation bootstrap.Installation, incarnation string) (bootstrap.Credential, error) {
	tx, err := h.deps.DB.BeginTx(ctx, nil)
	if err != nil {
		return bootstrap.Credential{}, err
	}
	defer tx.Rollback()
	q := h.deps.Rebind
	// This row serializes setup completion and all enrollment retries. Ordinary
	// SaaS registration cannot select a tenant for this endpoint.
	result, err := tx.ExecContext(ctx, q(`UPDATE platform_meta SET setup_completed=setup_completed WHERE singleton=1 AND setup_completed=TRUE`))
	if err != nil {
		return bootstrap.Credential{}, err
	}
	n, err := result.RowsAffected()
	if err != nil {
		return bootstrap.Credential{}, err
	}
	if n != 1 {
		return bootstrap.Credential{}, errInstallationWaiting
	}
	var tenant string
	if err := tx.QueryRowContext(ctx, q(`SELECT t.id FROM tenants t WHERE t.is_default=TRUE AND t.status='active' AND EXISTS(SELECT 1 FROM tenant_memberships m JOIN users u ON u.id=m.user_id WHERE m.tenant_id=t.id AND m.role='owner' AND m.status='active' AND u.is_platform_admin=TRUE AND u.status='active') ORDER BY t.created_at LIMIT 1`)).Scan(&tenant); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return bootstrap.Credential{}, errInstallationWaiting
		}
		return bootstrap.Credential{}, err
	}
	var storedTenant, node, storedIncarnation, hash, nonce string
	var revoked bool
	err = tx.QueryRowContext(ctx, q(`SELECT tenant_id,node_id,node_incarnation,bootstrap_hash,credential_nonce,revoked FROM node_installations WHERE id=?`), installation.ID).Scan(&storedTenant, &node, &storedIncarnation, &hash, &nonce, &revoked)
	secretHash := sha256.Sum256([]byte(installation.Secret))
	wantHash := hex.EncodeToString(secretHash[:])
	if err == nil {
		if revoked || storedTenant != tenant || storedIncarnation != incarnation || subtle.ConstantTimeCompare([]byte(hash), []byte(wantHash)) != 1 {
			return bootstrap.Credential{}, errInstallationRevoked
		}
	} else if errors.Is(err, sql.ErrNoRows) {
		node, nonce = h.store.id(), rand.Text()
		stamp := runtimeTimeString(h.store.now())
		token := installationToken(h.deps.Secret, installation.ID, node, incarnation, nonce)
		digest := sha256.Sum256([]byte(token))
		if _, err := tx.ExecContext(ctx, q(`INSERT INTO runtime_nodes(id,tenant_id,name,slug,kind,status,storage_root,token_hash,incarnation,created_at,updated_at) VALUES(?,?,? ,?,'server','offline','/workspace-data',?,?,?,?)`), node, tenant, "Compose node", "compose-"+installation.ID, hex.EncodeToString(digest[:]), incarnation, stamp, stamp); err != nil {
			return bootstrap.Credential{}, err
		}
		if _, err := tx.ExecContext(ctx, q(`INSERT INTO node_installations(id,tenant_id,node_id,node_incarnation,bootstrap_hash,credential_nonce,created_at) VALUES(?,?,?,?,?,?,?)`), installation.ID, tenant, node, incarnation, wantHash, nonce, stamp); err != nil {
			return bootstrap.Credential{}, err
		}
	} else {
		return bootstrap.Credential{}, err
	}
	token := installationToken(h.deps.Secret, installation.ID, node, incarnation, nonce)
	digest := sha256.Sum256([]byte(token))
	var currentHash string
	if err := tx.QueryRowContext(ctx, q(`SELECT token_hash FROM runtime_nodes WHERE id=? AND tenant_id=? AND incarnation=? AND kind='server' AND is_shared=FALSE`), node, tenant, incarnation).Scan(&currentHash); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return bootstrap.Credential{}, errInstallationRevoked
		}
		return bootstrap.Credential{}, err
	}
	if subtle.ConstantTimeCompare([]byte(currentHash), []byte(hex.EncodeToString(digest[:]))) != 1 {
		return bootstrap.Credential{}, errInstallationRevoked
	}
	if !h.deps.MultiTenant {
		if err := bindComposeDefaultSpace(ctx, tx, q, tenant, node); err != nil {
			return bootstrap.Credential{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return bootstrap.Credential{}, err
	}
	return bootstrap.Credential{InstallationID: installation.ID, NodeID: node, NodeIncarnation: incarnation, Token: token}, nil
}

// bindComposeDefaultSpace runs on every enrollment, so a retry also adopts a
// default Space created or restored after the first one. Only a Space that never
// had a workspace moves, and only from no node or a node that no longer exists.
func bindComposeDefaultSpace(ctx context.Context, tx *sql.Tx, q func(string) string, tenant, node string) error {
	if _, err := tx.ExecContext(ctx, q(`UPDATE spaces SET runtime_node_id=? WHERE tenant_id=? AND slug='default' AND (runtime_node_id IS NULL OR NOT EXISTS (SELECT 1 FROM runtime_nodes n WHERE n.id=spaces.runtime_node_id)) AND workspace_kind='container' AND workspace_generation=0 AND current_workspace_instance_id IS NULL AND workspace_status IN ('ready','stopped')`), node, tenant); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, q(`UPDATE computers SET runtime_node_id=? WHERE tenant_id=? AND (runtime_node_id IS NULL OR NOT EXISTS (SELECT 1 FROM runtime_nodes n WHERE n.id=computers.runtime_node_id)) AND provider='server' AND legacy_workspace_kind='container' AND space_id IN (SELECT id FROM spaces WHERE tenant_id=? AND slug='default' AND runtime_node_id=?)`), node, tenant, tenant, node)
	return err
}
