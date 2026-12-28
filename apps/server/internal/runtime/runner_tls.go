package runtime

import (
	"encoding/base64"
	"net/http"
	"time"
)

// Only the dedicated listener verifies node certificates against the operator's
// CA. No CN, request Host, forwarded certificate, or agent-supplied ID is trusted.
func (h *handler) runnerIdentity(r *http.Request, kind, id string) bool {
	if r.TLS == nil {
		return h.deps.DevHTTP
	}
	if len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 || id == "" {
		return false
	}
	leaf := r.TLS.PeerCertificates[0]
	if !time.Now().Before(leaf.NotAfter) || len(leaf.URIs) != 1 || leaf.URIs[0].String() != "spiffe://zakura/"+kind+"/"+id {
		return false
	}
	if kind == "node" && h.deps.DeviceIssuer != nil {
		var current string
		if err := h.deps.DB.QueryRowContext(r.Context(), h.deps.Rebind(`SELECT device_certificate FROM runtime_nodes WHERE id=?`), id).Scan(&current); err != nil {
			return false
		}
		if current != "" || leaf.CheckSignatureFrom(h.deps.DeviceIssuer.Authority()) == nil {
			return current == base64.StdEncoding.EncodeToString(leaf.Raw)
		}
	}
	return true
}

func (h *handler) hubIdentity(r *http.Request, nodeID, incarnation string) bool {
	if incarnation == "" {
		return h.runnerIdentity(r, "node", nodeID)
	}
	// cacheRuntimeNodeToken already checked that this enrollment is current.
	return h.nodeInstallation != nil && h.runnerIdentity(r, "installation", h.nodeInstallation.ID)
}

// WebSocket upgrades outlive HTTP timeouts. Expire the connection even if the
// application never sends another request. Reloaded certificates apply on dial.
func expireRunnerTLS(r *http.Request, s *runnerSession) func() {
	if r.TLS == nil {
		return func() {}
	}
	until := r.TLS.PeerCertificates[0].NotAfter
	for _, cert := range r.TLS.VerifiedChains[0] {
		if cert.NotAfter.Before(until) {
			until = cert.NotAfter
		}
	}
	timer := time.AfterFunc(time.Until(until), func() { s.close(errInstallationRevoked) })
	return func() { timer.Stop() }
}
