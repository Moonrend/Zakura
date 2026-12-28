package runtime

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
	"github.com/go-chi/chi/v5"
)

const unmanagedDevice = `kind IN ('computer','server','runner') AND token_hash IS NOT NULL AND token_hash<>'' AND NOT EXISTS (SELECT 1 FROM node_installations WHERE node_id=runtime_nodes.id)`
const pendingDevice = unmanagedDevice + ` AND status='offline' AND device_certificate=''`

// Neither the install capability nor the eventual runtime token is persisted
// in plaintext. Reconstruct only pending capabilities for authorized viewers.
type runnerGrant struct {
	ID, Tenant, Kind, TokenHash, Nonce string
	Shared                             bool
	Until                              int64
	snapshot                           *runnerInstallSnapshot
}

func (h *handler) grantToken(g runnerGrant) string {
	mac := hmac.New(sha256.New, h.deps.Secret)
	mac.Write([]byte("runner-install-v1\x00"))
	_ = json.NewEncoder(mac).Encode(g)
	return "ins_" + strconv.FormatInt(g.Until, 10) + "_" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

func (h *handler) pendingGrant(ctx context.Context, id string) (runnerGrant, error) {
	var g runnerGrant
	err := h.deps.DB.QueryRowContext(ctx, h.deps.Rebind(`SELECT id,tenant_id,kind,token_hash,install_nonce,is_shared,install_expires FROM runtime_nodes WHERE id=? AND install_nonce<>'' AND install_expires>? AND `+pendingDevice), id, h.deps.Clock().Unix()).Scan(&g.ID, &g.Tenant, &g.Kind, &g.TokenHash, &g.Nonce, &g.Shared, &g.Until)
	return g, err
}

func (h *handler) currentRunnerGrant(ctx context.Context, id string) (string, error) {
	g, err := h.pendingGrant(ctx, id)
	if err != nil {
		return "", err
	}
	return h.grantToken(g), nil
}

func (h *handler) issueRunnerGrant(ctx context.Context, actor httpx.Principal, id string) (string, error) {
	if h.deps.DeviceIssuer == nil || h.authorizeRuntimeNodeInstall(ctx, actor, id) != nil {
		return "", errRuntimeNodeInstallForbidden
	}
	now := h.deps.Clock()
	result, err := h.deps.DB.ExecContext(ctx, h.deps.Rebind(`UPDATE runtime_nodes SET install_nonce=?,install_expires=? WHERE id=? AND tenant_id=? AND (is_shared=FALSE OR ?) AND connection_generation=0 AND last_seen_at IS NULL AND install_expires<=? AND `+pendingDevice), rand.Text(), now.Add(15*time.Minute).Unix(), id, actor.TenantID, actor.IsPlatformAdmin, now.Unix())
	if err != nil {
		return "", err
	}
	if n, _ := result.RowsAffected(); n != 1 {
		return "", errRuntimeNodeInstallForbidden
	}
	return h.currentRunnerGrant(ctx, id)
}

func (h *handler) installCredential(ctx context.Context, id string) string {
	if h.deps.DeviceIssuer != nil {
		token, _ := h.currentRunnerGrant(ctx, id)
		return token
	}
	cached, _ := runnerTokenCache.Load(id)
	token, _ := cached.(string)
	return token
}

func (h *handler) validGrant(r *http.Request, id string) (runnerGrant, bool) {
	if h.deps.DeviceIssuer == nil || r.TLS == nil || len(r.TLS.VerifiedChains) != 0 || len(r.Header.Values("Authorization")) != 1 || !strings.HasPrefix(r.Header.Get("Authorization"), "Bearer ins_") {
		return runnerGrant{}, false
	}
	g, err := h.pendingGrant(r.Context(), id)
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if err == sql.ErrNoRows {
		return h.offlineGrant(r.Context(), id, token)
	}
	return g, err == nil && hmac.Equal([]byte(token), []byte(h.grantToken(g)))
}

func runnerCertificateRevoked(encoded string) bool {
	return activeRunnerCertificate(encoded) == nil
}

// Callers separately verify the issuer, lifetime and device binding.
func activeRunnerCertificate(encoded string) *x509.Certificate {
	der, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return nil
	}
	c, err := x509.ParseCertificate(der)
	if err != nil {
		return nil
	}
	for _, s := range strings.Split(os.Getenv("ZAKURA_RUNNER_REVOKED_SERIALS"), ",") {
		if n, ok := new(big.Int).SetString(strings.TrimSpace(s), 16); ok && n.Cmp(c.SerialNumber) == 0 {
			return nil
		}
	}
	return c
}

func (h *handler) deviceCertificate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := chi.URLParam(r, "id")
	if r.TLS == nil || h.deps.DeviceIssuer == nil || r.URL.RawQuery != "" {
		http.NotFound(w, r)
		return
	}
	var input struct {
		CSR       []byte
		TokenHash string
		Kind      string
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8192)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if dec.Decode(&input) != nil || dec.Decode(new(any)) != io.EOF || len(input.CSR) > 1024 {
		httpx.Error(w, 400, "invalid CSR")
		return
	}
	var previous *x509.Certificate
	var result sql.Result
	var grant runnerGrant
	renewal := len(r.TLS.VerifiedChains) > 0
	if renewal != strings.HasSuffix(r.URL.Path, "/renew") {
		http.NotFound(w, r)
		return
	}
	if renewal {
		if !h.runnerIdentity(r, "node", id) || !h.authorizeRunnerNode(r, id) || input.TokenHash != "" {
			httpx.Error(w, 403, "renewal denied")
			return
		}
		previous = r.TLS.PeerCertificates[0]
		if time.Until(previous.NotAfter) > 10*24*time.Hour || runnerCertificateRevoked(base64.StdEncoding.EncodeToString(previous.Raw)) || previous.CheckSignatureFrom(h.deps.DeviceIssuer.Authority()) != nil {
			httpx.Error(w, 403, "renewal denied")
			return
		}
	} else {
		g, ok := h.validGrant(r, id)
		grant = g
		hash, err := hex.DecodeString(input.TokenHash)
		if !ok || err != nil || len(hash) != sha256.Size || input.Kind != installKind(g.Kind) {
			httpx.Error(w, 403, "installation denied")
			return
		}
		input.TokenHash = hex.EncodeToString(hash)
	}
	der, err := h.deps.DeviceIssuer.Sign(id, input.CSR, previous)
	if err != nil {
		httpx.Error(w, 400, "invalid certificate request")
		return
	}
	encoded := base64.StdEncoding.EncodeToString(der)
	// Sign before the CAS so a signer failure cannot burn the authorization.
	// Only the database winner can ever return a certificate to the client.

	if s := grant.snapshot; s != nil {
		if grant.Until <= h.deps.Clock().Unix() || h.hub.current(id, s.ConnectionGeneration) != nil {
			httpx.Error(w, 403, "authorization no longer valid")
			return
		}
		update := s.match(h.deps.Gorm.WithContext(r.Context())).UpdateColumns(map[string]any{
			"device_certificate": encoded, "token_hash": input.TokenHash, "install_nonce": "", "install_expires": 0,
		})
		if update.Error != nil {
			httpx.Error(w, 503, "certificate storage unavailable")
		} else if update.RowsAffected != 1 {
			httpx.Error(w, 403, "authorization no longer valid")
		} else {
			h.writeDeviceCertificate(w, encoded)
		}
		return
	}
	if renewal {
		sum := sha256.Sum256([]byte(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")))
		result, err = h.deps.DB.ExecContext(r.Context(), h.deps.Rebind(`UPDATE runtime_nodes SET device_certificate=? WHERE id=? AND token_hash=? AND device_certificate=? AND status IN ('online','offline','draining') AND `+unmanagedDevice), encoded, id, hex.EncodeToString(sum[:]), base64.StdEncoding.EncodeToString(previous.Raw))
	} else {
		result, err = h.deps.DB.ExecContext(r.Context(), h.deps.Rebind(`UPDATE runtime_nodes SET device_certificate=?,token_hash=?,install_nonce='',install_expires=0 WHERE id=? AND tenant_id=? AND kind=? AND is_shared=? AND token_hash=? AND install_nonce=? AND install_expires=? AND install_expires>? AND `+pendingDevice), encoded, input.TokenHash, id, grant.Tenant, grant.Kind, grant.Shared, grant.TokenHash, grant.Nonce, grant.Until, h.deps.Clock().Unix())
	}
	var changed int64
	if err == nil {
		changed, err = result.RowsAffected()
	}
	if err != nil {
		httpx.Error(w, 503, "certificate storage unavailable")
		return
	}
	if changed != 1 {
		httpx.Error(w, 403, "authorization no longer valid")
		return
	}
	h.writeDeviceCertificate(w, encoded)
}

// A lost HTTP response must not require a second issuance. This endpoint only
// retrieves the public leaf already bound to the locally saved credential.
func (h *handler) recoverDeviceCertificate(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	id := chi.URLParam(r, "id")
	if h.deps.DeviceIssuer == nil || r.TLS == nil || len(r.TLS.VerifiedChains) != 0 || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 {
		httpx.Error(w, 403, "denied")
		return
	}
	var cert, hash string
	err := h.deps.DB.QueryRowContext(r.Context(), h.deps.Rebind(`SELECT device_certificate,token_hash FROM runtime_nodes WHERE id=? AND `+unmanagedDevice), id).Scan(&cert, &hash)
	proof := sha256.Sum256([]byte("runner-recovery-v1/" + id + "/" + hash))
	if err != nil || !hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Recovery "+hex.EncodeToString(proof[:]))) || runnerCertificateRevoked(cert) {
		httpx.Error(w, 403, "denied")
		return
	}
	h.writeDeviceCertificate(w, cert)
}

func (h *handler) writeDeviceCertificate(w http.ResponseWriter, encoded string) {
	d := h.deps.DeviceIssuer
	result := map[string]any{"certificate": encoded, "issuer": d.Authority().Raw, "serverRoots": d.ServerRoots}
	if name := h.tunnelServerName(); name != "" {
		result["tunnelServerName"] = name
	}
	httpx.JSON(w, 200, result)
}

func installKind(kind string) string {
	if kind == "server" {
		return kind
	}
	return "computer"
}
