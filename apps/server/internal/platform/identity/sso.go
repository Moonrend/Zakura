package identity

import (
	"context"
	"crypto/ed25519"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/db/models"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/httpx"
)

type ssoConfig struct {
	TenantID, TenantSlug, TenantName, Protocol, Issuer, ClientID, ClientSecretEnc, AuthorizeURL, TokenURL, JWKSURL, UserinfoURL, Scopes, IDPEntityID, IDPSSOURL, IDPCertificateEnc, DefaultRole string
	JIT, Enforce                                                                                                                                                                                bool
}

type enterpriseSSOIdentity struct {
	Provider string
	Subject  string
}

type enterpriseSSOAccount struct {
	ID, Email, Name, Status string
	IsPlatformAdmin         bool
}

func enterpriseSSOProvider(tenantID, protocol string, trustParts ...string) string {
	h := sha256.New()
	_, _ = h.Write([]byte("enterprise-sso-v1\x00" + tenantID + "\x00" + protocol))
	for _, part := range trustParts {
		_, _ = h.Write([]byte("\x00" + part))
	}
	return "enterprise-sso:" + hex.EncodeToString(h.Sum(nil))
}

func oidcSSOIdentity(cfg ssoConfig, claims jwt.MapClaims) (enterpriseSSOIdentity, error) {
	issuer := strings.TrimSpace(cfg.Issuer)
	clientID := strings.TrimSpace(cfg.ClientID)
	jwksURL := strings.TrimSpace(cfg.JWKSURL)
	subject, _ := claims["sub"].(string)
	if issuer == "" || clientID == "" || jwksURL == "" {
		return enterpriseSSOIdentity{}, errors.New("OIDC provider identity is incomplete")
	}
	if subject == "" {
		return enterpriseSSOIdentity{}, errors.New("identity token has no subject")
	}
	return enterpriseSSOIdentity{Provider: enterpriseSSOProvider(cfg.TenantID, "oidc", issuer, clientID, jwksURL), Subject: subject}, nil
}

func samlAssertionIdentity(cfg ssoConfig, assertion *xmlNode, certificate []byte) (enterpriseSSOIdentity, string, string, error) {
	subjectNode := assertion.firstNS("Subject", samlAssertionNS)
	if subjectNode == nil {
		return enterpriseSSOIdentity{}, "", "", errors.New("SAML assertion contains no subject")
	}
	nameID := subjectNode.firstNS("NameID", samlAssertionNS)
	if nameID == nil || strings.TrimSpace(nameID.text()) == "" {
		return enterpriseSSOIdentity{}, "", "", errors.New("SAML assertion contains no NameID")
	}
	providerID := strings.TrimSpace(cfg.IDPEntityID)
	cert, err := parseCertificate(string(certificate))
	if err != nil || providerID == "" {
		return enterpriseSSOIdentity{}, "", "", errors.New("SAML provider identity is incomplete")
	}
	fingerprint := sha256.Sum256(cert.Raw)
	identity := enterpriseSSOIdentity{
		Provider: enterpriseSSOProvider(cfg.TenantID, "saml", providerID, hex.EncodeToString(fingerprint[:])),
		Subject:  strings.TrimSpace(nameID.text()),
	}
	email := samlAttribute(assertion, "email", "mail", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress")
	if email == "" && validEmail(identity.Subject) {
		email = identity.Subject
	}
	if !validEmail(email) {
		return enterpriseSSOIdentity{}, "", "", errors.New("SAML assertion contains no valid email")
	}
	name := samlAttribute(assertion, "name", "displayName", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/name")
	return identity, email, name, nil
}

func (s *Service) discoverOIDCSSO(ctx context.Context, cfg *ssoConfig) error {
	if cfg.AuthorizeURL != "" && cfg.TokenURL != "" && cfg.JWKSURL != "" {
		for _, endpoint := range []string{cfg.AuthorizeURL, cfg.TokenURL, cfg.JWKSURL} {
			if !s.validSSOURL(endpoint) {
				return errors.New("OIDC configuration contains an invalid endpoint")
			}
		}
		return nil
	}
	issuer := strings.TrimRight(strings.TrimSpace(cfg.Issuer), "/")
	if issuer == "" || !s.validSSOURL(issuer) {
		return errors.New("OIDC issuer or endpoints are incomplete")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, issuer+"/.well-known/openid-configuration", nil)
	if err != nil {
		return errors.New("OIDC discovery URL is invalid")
	}
	req.Header.Set("Accept", "application/json")
	resp, err := s.ssoHTTPClient().Do(req)
	if err != nil {
		return errors.New("OIDC discovery failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("OIDC discovery returned HTTP %d", resp.StatusCode)
	}
	var metadata struct {
		Issuer       string `json:"issuer"`
		AuthorizeURL string `json:"authorization_endpoint"`
		TokenURL     string `json:"token_endpoint"`
		JWKSURL      string `json:"jwks_uri"`
		UserinfoURL  string `json:"userinfo_endpoint"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, (1<<20)+1)).Decode(&metadata); err != nil || strings.TrimRight(metadata.Issuer, "/") != issuer {
		return errors.New("OIDC discovery document is invalid")
	}
	for _, endpoint := range []string{metadata.AuthorizeURL, metadata.TokenURL, metadata.JWKSURL} {
		if !s.validSSOURL(endpoint) {
			return errors.New("OIDC discovery returned an invalid endpoint")
		}
	}
	if cfg.AuthorizeURL == "" {
		cfg.AuthorizeURL = metadata.AuthorizeURL
	}
	if cfg.TokenURL == "" {
		cfg.TokenURL = metadata.TokenURL
	}
	if cfg.JWKSURL == "" {
		cfg.JWKSURL = metadata.JWKSURL
	}
	if cfg.UserinfoURL == "" && s.validSSOURL(metadata.UserinfoURL) {
		cfg.UserinfoURL = metadata.UserinfoURL
	}
	for _, endpoint := range []string{cfg.AuthorizeURL, cfg.TokenURL, cfg.JWKSURL} {
		if !s.validSSOURL(endpoint) {
			return errors.New("OIDC configuration contains an invalid endpoint")
		}
	}
	return nil
}

func (s *Service) allowPrivateSSO() bool {
	return s.deps != nil && s.deps.AllowPrivateUpstreams && !s.deps.MultiTenant
}

func (s *Service) validSSOURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return false
	}
	host := strings.TrimSuffix(strings.ToLower(strings.Trim(u.Hostname(), "[]")), ".")
	if u.Scheme == "http" {
		return s.allowPrivateSSO() && (host == "localhost" || host == "127.0.0.1" || host == "::1")
	}
	if u.Scheme != "https" {
		return false
	}
	if s.allowPrivateSSO() {
		return true
	}
	if strings.Contains(host, "%") || host == "localhost" || strings.HasSuffix(host, ".localhost") || strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal") || host == "metadata.google.internal" {
		return false
	}
	if ip := net.ParseIP(host); ip != nil && privateOrLocalIP(ip) {
		return false
	}
	return true
}

func (s *Service) ssoHTTPClient() *http.Client {
	if s.deps != nil && s.deps.HTTPClient != nil {
		return s.deps.HTTPClient
	}
	return s.newSafeHTTPClient(10*time.Second, s.allowPrivateSSO())
}

func (s *Service) loadSSO(ctx context.Context, slug string) (ssoConfig, error) {
	var c ssoConfig
	var row struct {
		TenantID          string `gorm:"column:tenant_id"`
		TenantSlug        string `gorm:"column:tenant_slug"`
		TenantName        string `gorm:"column:tenant_name"`
		Protocol          string `gorm:"column:protocol"`
		Issuer            string `gorm:"column:issuer"`
		ClientID          string `gorm:"column:client_id"`
		ClientSecretEnc   string `gorm:"column:client_secret_enc"`
		AuthorizeURL      string `gorm:"column:authorize_url"`
		TokenURL          string `gorm:"column:token_url"`
		JWKSURL           string `gorm:"column:jwks_url"`
		UserinfoURL       string `gorm:"column:userinfo_url"`
		Scopes            string `gorm:"column:scopes"`
		IDPEntityID       string `gorm:"column:idp_entity_id"`
		IDPSSOURL         string `gorm:"column:idp_sso_url"`
		IDPCertificateEnc string `gorm:"column:idp_certificate_enc"`
		JIT               bool   `gorm:"column:jit_enabled"`
		Enforce           bool   `gorm:"column:enforce_sso"`
		DefaultRole       string `gorm:"column:default_role"`
	}
	err := s.gdb(ctx).Table("tenants AS t").
		Select("t.id AS tenant_id,t.slug AS tenant_slug,t.name AS tenant_name,c.protocol,COALESCE(c.issuer,'') AS issuer,COALESCE(c.client_id,'') AS client_id,COALESCE(c.client_secret_enc,'') AS client_secret_enc,COALESCE(c.authorize_url,'') AS authorize_url,COALESCE(c.token_url,'') AS token_url,COALESCE(c.jwks_url,'') AS jwks_url,COALESCE(c.userinfo_url,'') AS userinfo_url,c.scopes,COALESCE(c.idp_entity_id,'') AS idp_entity_id,COALESCE(c.idp_sso_url,'') AS idp_sso_url,COALESCE(c.idp_certificate_enc,'') AS idp_certificate_enc,c.jit_enabled,c.enforce_sso,c.default_role").
		Joins("JOIN tenant_sso_configs c ON c.tenant_id = t.id").
		Where("t.slug = ? AND t.status = 'active' AND c.enabled = ?", slug, true).
		Take(&row).Error
	c = ssoConfig{TenantID: row.TenantID, TenantSlug: row.TenantSlug, TenantName: row.TenantName, Protocol: row.Protocol, Issuer: row.Issuer, ClientID: row.ClientID, ClientSecretEnc: row.ClientSecretEnc, AuthorizeURL: row.AuthorizeURL, TokenURL: row.TokenURL, JWKSURL: row.JWKSURL, UserinfoURL: row.UserinfoURL, Scopes: row.Scopes, IDPEntityID: row.IDPEntityID, IDPSSOURL: row.IDPSSOURL, IDPCertificateEnc: row.IDPCertificateEnc, JIT: row.JIT, Enforce: row.Enforce, DefaultRole: row.DefaultRole}
	return c, err
}
func (s *Service) discoverSSO(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Email string `json:"email"`
	}
	if httpx.DecodeJSON(r, &b) != nil || !strings.Contains(b.Email, "@") {
		httpx.JSON(w, 200, map[string]any{"sso": false})
		return
	}
	domain := strings.ToLower(strings.TrimSpace(strings.SplitN(b.Email, "@", 2)[1]))
	var row struct {
		Slug     string `gorm:"column:slug"`
		Protocol string `gorm:"column:protocol"`
		Required bool   `gorm:"column:required"`
	}
	err := s.gdb(r.Context()).Table("tenant_domains AS d").
		Select("t.slug AS slug,c.protocol,(c.enforce_sso OR d.join_mode='sso_required') AS required").
		Joins("JOIN tenants t ON t.id = d.tenant_id").
		Joins("JOIN tenant_sso_configs c ON c.tenant_id = t.id").
		Where("d.domain = ? AND d.verified_at IS NOT NULL AND c.enabled = ? AND t.status = ?", domain, true, "active").
		Take(&row).Error
	if err != nil {
		httpx.JSON(w, 200, map[string]any{"sso": false})
		return
	}
	httpx.JSON(w, 200, map[string]any{"sso": true, "required": row.Required, "protocol": row.Protocol, "tenantSlug": row.Slug})
}
func (s *Service) startSSO(w http.ResponseWriter, r *http.Request) {
	protocol := httpx.Param(r, "protocol")
	var b struct {
		TenantSlug string `json:"tenantSlug"`
		Email      string `json:"email"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "invalid request")
		return
	}
	slug := strings.TrimSpace(b.TenantSlug)
	if slug == "" && strings.Contains(b.Email, "@") {
		domain := strings.ToLower(strings.TrimSpace(strings.SplitN(b.Email, "@", 2)[1]))
		var row struct {
			Slug string `gorm:"column:slug"`
		}
		if s.gdb(r.Context()).Table("tenant_domains AS d").
			Select("t.slug AS slug").
			Joins("JOIN tenants t ON t.id = d.tenant_id").
			Where("d.domain = ? AND d.verified_at IS NOT NULL", domain).
			Take(&row).Error == nil {
			slug = row.Slug
		}
	}
	if slug == "" {
		httpx.Error(w, 400, "unable to determine tenant")
		return
	}
	cfg, err := s.loadSSO(r.Context(), slug)
	if err != nil || cfg.Protocol != protocol {
		httpx.Error(w, 400, "SSO is not configured")
		return
	}
	if protocol == "oidc" {
		if err = s.discoverOIDCSSO(r.Context(), &cfg); err != nil {
			httpx.Error(w, 400, err.Error())
			return
		}
	}
	state := mustToken(24)
	verifier := mustToken(48)
	nonce := mustToken(24)
	err = s.gdb(r.Context()).Create(&models.SsoLoginState{ID: &state, TenantID: cfg.TenantID, Protocol: protocol, CodeVerifier: &verifier, Nonce: &nonce, ExpiresAt: s.deps.Clock().UTC().Add(10 * time.Minute).Format(time.RFC3339Nano), CreatedAt: s.now()}).Error
	if err != nil {
		httpx.Error(w, 500, "state persistence failed")
		return
	}
	if protocol == "oidc" {
		challenge := sha256.Sum256([]byte(verifier))
		if !s.validSSOURL(cfg.AuthorizeURL) {
			httpx.Error(w, 400, "invalid authorize URL")
			return
		}
		u, err := url.Parse(cfg.AuthorizeURL)
		if err != nil {
			httpx.Error(w, 400, "invalid authorize URL")
			return
		}
		q := u.Query()
		q.Set("response_type", "code")
		q.Set("client_id", cfg.ClientID)
		q.Set("redirect_uri", s.deps.WebURL+"/console/sso/oidc/callback")
		q.Set("scope", cfg.Scopes)
		q.Set("state", state)
		q.Set("nonce", nonce)
		q.Set("code_challenge", base64.RawURLEncoding.EncodeToString(challenge[:]))
		q.Set("code_challenge_method", "S256")
		u.RawQuery = q.Encode()
		httpx.JSON(w, 200, map[string]any{"url": u.String(), "state": state})
		return
	}
	if protocol == "saml" {
		requestID := "_" + nonce
		acs := s.deps.PublicURL + "/api/auth/sso/saml/" + cfg.TenantSlug + "/acs"
		xmlRequest := fmt.Sprintf(`<samlp:AuthnRequest xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="%s" Version="2.0" IssueInstant="%s" AssertionConsumerServiceURL="%s"><saml:Issuer>%s</saml:Issuer></samlp:AuthnRequest>`, requestID, s.now(), xmlEscape(acs), xmlEscape(s.deps.PublicURL+"/saml/"+cfg.TenantSlug))
		if !s.validSSOURL(cfg.IDPSSOURL) {
			httpx.Error(w, 400, "invalid IdP URL")
			return
		}
		u, err := url.Parse(cfg.IDPSSOURL)
		if err != nil {
			httpx.Error(w, 400, "invalid IdP URL")
			return
		}
		q := u.Query()
		q.Set("SAMLRequest", base64.StdEncoding.EncodeToString([]byte(xmlRequest)))
		q.Set("RelayState", state)
		u.RawQuery = q.Encode()
		httpx.JSON(w, 200, map[string]any{"url": u.String(), "state": state})
		return
	}
	httpx.Error(w, 404, "unknown protocol")
}

func (s *Service) oidcCallback(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Code  string `json:"code"`
		State string `json:"state"`
	}
	if httpx.DecodeJSON(r, &b) != nil || b.Code == "" || b.State == "" {
		httpx.Error(w, 400, "code and state required")
		return
	}
	var cfg ssoConfig
	var verifier, nonce, stateID string
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		if e := tx.QueryRowContext(r.Context(), s.q(`SELECT st.id,st.code_verifier,st.nonce,t.id,t.slug,t.name,c.protocol,COALESCE(c.issuer,''),COALESCE(c.client_id,''),COALESCE(c.client_secret_enc,''),COALESCE(c.authorize_url,''),COALESCE(c.token_url,''),COALESCE(c.jwks_url,''),COALESCE(c.userinfo_url,''),c.scopes,c.jit_enabled,c.enforce_sso,c.default_role FROM sso_login_states st JOIN tenants t ON t.id=st.tenant_id JOIN tenant_sso_configs c ON c.tenant_id=t.id WHERE st.id=? AND st.protocol='oidc' AND st.expires_at>? AND c.enabled=TRUE`), b.State, s.now()).Scan(&stateID, &verifier, &nonce, &cfg.TenantID, &cfg.TenantSlug, &cfg.TenantName, &cfg.Protocol, &cfg.Issuer, &cfg.ClientID, &cfg.ClientSecretEnc, &cfg.AuthorizeURL, &cfg.TokenURL, &cfg.JWKSURL, &cfg.UserinfoURL, &cfg.Scopes, &cfg.JIT, &cfg.Enforce, &cfg.DefaultRole); e != nil {
			return errors.New("invalid or expired state")
		}
		res, e := tx.ExecContext(r.Context(), s.q(`DELETE FROM sso_login_states WHERE id=?`), stateID)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return errors.New("state already used")
		}
		return nil
	})
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	if err = s.discoverOIDCSSO(r.Context(), &cfg); err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	clientSecret := ""
	if cfg.ClientSecretEnc != "" {
		plain, e := open(s.deps.Secret, cfg.ClientSecretEnc)
		if e != nil {
			httpx.Error(w, 500, "client secret unavailable")
			return
		}
		clientSecret = string(plain)
	}
	form := url.Values{"grant_type": {"authorization_code"}, "code": {b.Code}, "client_id": {cfg.ClientID}, "redirect_uri": {s.deps.WebURL + "/console/sso/oidc/callback"}, "code_verifier": {verifier}}
	if clientSecret != "" {
		form.Set("client_secret", clientSecret)
	}
	if !s.validSSOURL(cfg.TokenURL) {
		httpx.Error(w, 400, "invalid token URL")
		return
	}
	req, _ := http.NewRequestWithContext(r.Context(), http.MethodPost, cfg.TokenURL, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, e := s.ssoHTTPClient().Do(req)
	if e != nil {
		httpx.Error(w, 400, "identity provider token exchange failed")
		return
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		httpx.Error(w, 400, "identity provider rejected the exchange")
		return
	}
	var tokenResp struct {
		IDToken string `json:"id_token"`
	}
	if json.Unmarshal(raw, &tokenResp) != nil || tokenResp.IDToken == "" {
		httpx.Error(w, 400, "identity provider returned no id_token")
		return
	}
	claims, e := s.verifyOIDCToken(r.Context(), cfg, tokenResp.IDToken, nonce)
	if e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	identity, e := oidcSSOIdentity(cfg, claims)
	if e != nil {
		httpx.Error(w, 400, e.Error())
		return
	}
	email, _ := claims["email"].(string)
	name, _ := claims["name"].(string)
	if !validEmail(strings.ToLower(strings.TrimSpace(email))) {
		httpx.Error(w, 400, "identity token has no valid email")
		return
	}
	s.finishSSOLogin(w, r, cfg, identity, email, name, "oidc")
}
func (s *Service) verifyOIDCToken(ctx context.Context, cfg ssoConfig, raw, nonce string) (jwt.MapClaims, error) {
	if !s.validSSOURL(cfg.JWKSURL) {
		return nil, errors.New("invalid JWKS URL")
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, cfg.JWKSURL, nil)
	resp, err := s.ssoHTTPClient().Do(req)
	if err != nil {
		return nil, errors.New("JWKS fetch failed")
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	var set struct {
		Keys []struct {
			Kty string `json:"kty"`
			Kid string `json:"kid"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
		}
	}
	if json.Unmarshal(body, &set) != nil {
		return nil, errors.New("invalid JWKS")
	}
	unverified := jwt.MapClaims{}
	parsed, _, err := new(jwt.Parser).ParseUnverified(raw, unverified)
	if err != nil {
		return nil, errors.New("invalid id_token")
	}
	kid, _ := parsed.Header["kid"].(string)
	var key any
	for _, j := range set.Keys {
		if kid != "" && j.Kid != kid {
			continue
		}
		switch j.Kty {
		case "RSA":
			nBytes, e1 := base64.RawURLEncoding.DecodeString(j.N)
			eBytes, e2 := base64.RawURLEncoding.DecodeString(j.E)
			if e1 == nil && e2 == nil {
				e := 0
				for _, b := range eBytes {
					e = e<<8 + int(b)
				}
				key = &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}
			}
		case "OKP":
			if j.Crv == "Ed25519" {
				x, _ := base64.RawURLEncoding.DecodeString(j.X)
				if len(x) == ed25519.PublicKeySize {
					key = ed25519.PublicKey(x)
				}
			}
		}
		if key != nil {
			break
		}
	}
	if key == nil {
		return nil, errors.New("signing key not found")
	}
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) { return key, nil }, jwt.WithIssuer(cfg.Issuer), jwt.WithAudience(cfg.ClientID), jwt.WithExpirationRequired())
	if err != nil || !token.Valid {
		return nil, fmt.Errorf("identity token verification failed: %w", err)
	}
	if got, _ := claims["nonce"].(string); got != nonce {
		return nil, errors.New("identity token nonce mismatch")
	}
	return claims, nil
}
func (s *Service) finishSSOLogin(w http.ResponseWriter, r *http.Request, cfg ssoConfig, identity enterpriseSSOIdentity, email, name, protocol string) {
	result, err := s.ssoLoginResult(r.Context(), cfg, identity, email, name, s.requestIP(r), r.UserAgent(), protocol)
	if err != nil {
		status := http.StatusBadRequest
		if strings.Contains(err.Error(), "suspended") || strings.Contains(err.Error(), "not provisioned") || strings.Contains(err.Error(), "not linked") || strings.Contains(err.Error(), "not verified") {
			status = http.StatusForbidden
		}
		httpx.Error(w, status, err.Error())
		return
	}
	delete(result, "_userId")
	httpx.JSON(w, 200, result)
}

func (s *Service) ssoLoginResult(ctx context.Context, cfg ssoConfig, identity enterpriseSSOIdentity, email, name, ip, userAgent, protocol string) (map[string]any, error) {
	email = strings.ToLower(strings.TrimSpace(email))
	account, err := s.resolveEnterpriseSSOAccount(ctx, cfg, identity, email, name, protocol)
	if err != nil {
		return nil, err
	}
	uid := account.ID
	defaultRole := cfg.DefaultRole
	if defaultRole != "owner" && defaultRole != "admin" && defaultRole != "member" {
		defaultRole = "member"
	}
	var role string
	now := s.now()
	err = appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
		var existingRole, existingStatus string
		qErr := tx.QueryRowContext(ctx, s.q(`SELECT role,status FROM tenant_memberships WHERE tenant_id=? AND user_id=?`), cfg.TenantID, uid).Scan(&existingRole, &existingStatus)
		if qErr == nil {
			if existingStatus != "active" {
				return errors.New("membership suspended")
			}
			role = existingRole
			return nil
		}
		if !errors.Is(qErr, sql.ErrNoRows) {
			return qErr
		}
		role = defaultRole
		_, e := tx.ExecContext(ctx, s.q(`INSERT INTO tenant_memberships(id,tenant_id,user_id,role,status,created_at,updated_at) VALUES(?,?,?,?,'active',?,?)`), s.deps.NewID(), cfg.TenantID, uid, role, now, now)
		return e
	})
	if err != nil {
		if strings.Contains(err.Error(), "suspended") {
			return nil, err
		}
		return nil, errors.New("membership update failed")
	}
	t := Tenant{ID: cfg.TenantID, Slug: cfg.TenantSlug, Name: cfg.TenantName}
	u := User{ID: uid, Email: account.Email, Name: account.Name, IsPlatformAdmin: account.IsPlatformAdmin}
	methods, mfaEnabled, required, decisionErr := s.mfaDecision(ctx, uid, role)
	if decisionErr != nil {
		return nil, decisionErr
	}
	if required && len(methods) == 0 {
		ticket, e := s.issueAuthToken(ctx, "mfa_enrollment", uid, map[string]any{"tenantId": cfg.TenantID, "role": role})
		if e != nil {
			return nil, e
		}
		return map[string]any{"mfaEnrollmentRequired": true, "mfaEnrollmentTicket": ticket, "methods": []string{"totp"}, "code": "mfa_enrollment_required", "tenant": t, "_userId": uid}, nil
	}
	if (required || mfaEnabled) && len(methods) > 0 {
		ticket, e := s.issueAuthToken(ctx, "mfa_login", uid, map[string]any{"tenantId": cfg.TenantID, "role": role})
		if e != nil {
			return nil, e
		}
		return map[string]any{"mfaRequired": true, "mfaTicket": ticket, "methods": methods, "tenant": t, "_userId": uid}, nil
	}
	token, err := s.issueSession(ctx, u, t, role, ip, userAgent)
	if err != nil {
		return nil, errors.New("session issue failed")
	}
	_ = s.Audit(ctx, cfg.TenantID, "sso.login", uid, "user", uid, map[string]any{"protocol": protocol})
	s.recordLoginUsage(ctx, cfg.TenantID, uid, protocol)
	return map[string]any{"session": token, "tenant": t, "role": role, "_userId": uid}, nil
}

func (s *Service) resolveEnterpriseSSOAccount(ctx context.Context, cfg ssoConfig, identity enterpriseSSOIdentity, email, name, protocol string) (enterpriseSSOAccount, error) {
	var account enterpriseSSOAccount
	if identity.Provider == "" || identity.Subject == "" {
		return account, errors.New("SSO identity is incomplete")
	}
	if !validEmail(email) {
		return account, errors.New("SSO identity has no valid email")
	}
	profile, _ := json.Marshal(map[string]any{"email": email, "name": name, "protocol": protocol, "tenantId": cfg.TenantID})
	err := appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
		err := tx.QueryRowContext(ctx, s.q(`SELECT u.id,u.email,COALESCE(u.name,''),u.status,u.is_platform_admin FROM oauth_identities i JOIN users u ON u.id=i.user_id WHERE i.provider=? AND i.provider_user_id=?`), identity.Provider, identity.Subject).
			Scan(&account.ID, &account.Email, &account.Name, &account.Status, &account.IsPlatformAdmin)
		if err == nil {
			_, _ = tx.ExecContext(ctx, s.q(`UPDATE oauth_identities SET profile_json=?,updated_at=? WHERE provider=? AND provider_user_id=?`), string(profile), s.now(), identity.Provider, identity.Subject)
			return nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var existingUserID string
		err = tx.QueryRowContext(ctx, s.q(`SELECT id FROM users WHERE email=?`), email).Scan(&existingUserID)
		if err == nil {
			return errors.New("SSO identity is not linked to the existing account")
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if !cfg.JIT {
			return errors.New("account is not provisioned")
		}

		domain := strings.SplitN(email, "@", 2)[1]
		var verifiedDomain int
		if err = tx.QueryRowContext(ctx, s.q(`SELECT COUNT(*) FROM tenant_domains WHERE tenant_id=? AND domain=? AND verified_at IS NOT NULL`), cfg.TenantID, domain).Scan(&verifiedDomain); err != nil {
			return err
		}
		if verifiedDomain != 1 {
			return errors.New("email domain is not verified for this tenant")
		}

		now := s.now()
		account = enterpriseSSOAccount{ID: s.deps.NewID(), Email: email, Name: name, Status: "active"}
		if _, err = tx.ExecContext(ctx, s.q(`INSERT INTO users(id,email,name,is_platform_admin,status,email_verified_at,created_at,updated_at) VALUES(?,?,?,FALSE,'active',?,?,?)`), account.ID, email, name, now, now, now); err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, s.q(`INSERT INTO oauth_identities(id,provider,provider_user_id,user_id,profile_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`), s.deps.NewID(), identity.Provider, identity.Subject, account.ID, string(profile), now, now)
		return err
	})
	if err != nil {
		return enterpriseSSOAccount{}, err
	}
	if account.Status != "active" {
		return enterpriseSSOAccount{}, errors.New("account suspended")
	}
	return account, nil
}

func (s *Service) samlMetadata(w http.ResponseWriter, r *http.Request) {
	cfg, err := s.loadSSO(r.Context(), httpx.Param(r, "slug"))
	if err != nil || cfg.Protocol != "saml" {
		httpx.Error(w, 404, "SAML is not configured")
		return
	}
	entity := s.deps.PublicURL + "/saml/" + cfg.TenantSlug
	acs := s.deps.PublicURL + "/api/auth/sso/saml/" + cfg.TenantSlug + "/acs"
	w.Header().Set("Content-Type", "application/samlmetadata+xml")
	_, _ = fmt.Fprintf(w, `<?xml version="1.0"?><EntityDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata" entityID="%s"><SPSSODescriptor protocolSupportEnumeration="urn:oasis:names:tc:SAML:2.0:protocol"><AssertionConsumerService Binding="urn:oasis:names:tc:SAML:2.0:bindings:HTTP-POST" Location="%s" index="0" isDefault="true"/></SPSSODescriptor></EntityDescriptor>`, xmlEscape(entity), xmlEscape(acs))
}
func (s *Service) samlACS(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		s.samlFailure(w, r, errors.New("invalid SAML form"))
		return
	}
	rawResponse, state := r.Form.Get("SAMLResponse"), r.Form.Get("RelayState")
	if rawResponse == "" || state == "" {
		s.samlFailure(w, r, errors.New("SAMLResponse and RelayState required"))
		return
	}
	slug := httpx.Param(r, "slug")
	var cfg ssoConfig
	var nonce, stateID string
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		if e := tx.QueryRowContext(r.Context(), s.q(`SELECT st.id,st.nonce,t.id,t.slug,t.name,c.protocol,COALESCE(c.idp_entity_id,''),COALESCE(c.idp_sso_url,''),COALESCE(c.idp_certificate_enc,''),c.jit_enabled,c.enforce_sso,c.default_role FROM sso_login_states st JOIN tenants t ON t.id=st.tenant_id JOIN tenant_sso_configs c ON c.tenant_id=t.id WHERE st.id=? AND st.protocol='saml' AND st.expires_at>? AND t.slug=? AND c.enabled=TRUE`), state, s.now(), slug).Scan(&stateID, &nonce, &cfg.TenantID, &cfg.TenantSlug, &cfg.TenantName, &cfg.Protocol, &cfg.IDPEntityID, &cfg.IDPSSOURL, &cfg.IDPCertificateEnc, &cfg.JIT, &cfg.Enforce, &cfg.DefaultRole); e != nil {
			return errors.New("invalid or expired SAML state")
		}
		res, e := tx.ExecContext(r.Context(), s.q(`DELETE FROM sso_login_states WHERE id=?`), stateID)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return errors.New("SAML state already used")
		}
		return nil
	})
	if err != nil {
		s.samlFailure(w, r, err)
		return
	}
	decoded, err := base64.StdEncoding.DecodeString(removeSpace(rawResponse))
	if err != nil || len(decoded) > 2<<20 {
		s.samlFailure(w, r, errors.New("invalid SAML response encoding"))
		return
	}
	root, err := parseXMLDocument(decoded)
	if err != nil {
		s.samlFailure(w, r, errors.New("invalid SAML XML"))
		return
	}
	certRaw, err := open(s.deps.Secret, cfg.IDPCertificateEnc)
	if err != nil {
		s.samlFailure(w, r, errors.New("SAML certificate unavailable"))
		return
	}
	signed, err := verifySAMLSignature(root, string(certRaw))
	if err != nil {
		s.samlFailure(w, r, err)
		return
	}
	if statusNode := root.firstNS("Status", samlProtocolNS); statusNode != nil {
		if statusCode := statusNode.firstNS("StatusCode", samlProtocolNS); statusCode != nil && !strings.HasSuffix(statusCode.attr("Value"), ":Success") {
			s.samlFailure(w, r, errors.New("identity provider reported SAML failure"))
			return
		}
	}
	acs := s.deps.PublicURL + "/api/auth/sso/saml/" + cfg.TenantSlug + "/acs"
	if respDest := strings.TrimSpace(root.attr("Destination")); respDest != "" && respDest != acs {
		s.samlFailure(w, r, errors.New("SAML destination mismatch"))
		return
	}
	if respInResponseTo := strings.TrimSpace(root.attr("InResponseTo")); respInResponseTo != "" && respInResponseTo != "_"+nonce {
		s.samlFailure(w, r, errors.New("SAML request correlation failed"))
		return
	}
	var assertion *xmlNode
	if signed.Local == "Assertion" && (signed.URI == "" || signed.URI == samlAssertionNS) {
		assertion = signed
	} else {
		assertions := signed.childrenNS("Assertion", samlAssertionNS)
		if len(assertions) != 1 {
			s.samlFailure(w, r, errors.New("signed SAML assertion missing"))
			return
		}
		assertion = assertions[0]
	}
	assertionID := strings.TrimSpace(assertion.attr("ID"))
	if assertionID == "" {
		assertionID = strings.TrimSpace(assertion.attr("Id"))
	}
	if assertionID == "" {
		s.samlFailure(w, r, errors.New("SAML assertion ID missing"))
		return
	}
	issuer := assertion.firstNS("Issuer", samlAssertionNS)
	if issuer == nil || strings.TrimSpace(issuer.text()) != cfg.IDPEntityID {
		s.samlFailure(w, r, errors.New("SAML issuer mismatch"))
		return
	}
	notOnOrAfter, err := validateSAMLTimes(assertion, s.deps.Clock().UTC())
	if err != nil {
		s.samlFailure(w, r, err)
		return
	}
	entity := s.deps.PublicURL + "/saml/" + cfg.TenantSlug
	if !samlAudienceMatches(assertion, entity) {
		s.samlFailure(w, r, errors.New("SAML audience mismatch"))
		return
	}
	conf := samlSubjectConfirmationData(assertion)
	if conf == nil {
		s.samlFailure(w, r, errors.New("SAML subject confirmation missing"))
		return
	}
	if strings.TrimSpace(conf.attr("Recipient")) != acs {
		s.samlFailure(w, r, errors.New("SAML recipient mismatch"))
		return
	}
	if strings.TrimSpace(conf.attr("InResponseTo")) != "_"+nonce {
		s.samlFailure(w, r, errors.New("SAML request correlation failed"))
		return
	}
	identity, email, name, err := samlAssertionIdentity(cfg, assertion, certRaw)
	if err != nil {
		s.samlFailure(w, r, err)
		return
	}
	if err = s.recordSAMLAssertionReplay(r.Context(), cfg.TenantID, assertionID, notOnOrAfter); err != nil {
		s.samlFailure(w, r, err)
		return
	}
	result, err := s.ssoLoginResult(r.Context(), cfg, identity, strings.ToLower(strings.TrimSpace(email)), name, s.requestIP(r), r.UserAgent(), "saml")
	if err != nil {
		s.samlFailure(w, r, err)
		return
	}
	uid, _ := result["_userId"].(string)
	delete(result, "_userId")
	result["next"] = "/chat"
	ticket, err := s.issueAuthToken(r.Context(), "sso_exchange", uid, result)
	if err != nil {
		s.samlFailure(w, r, errors.New("SSO ticket issue failed"))
		return
	}
	http.Redirect(w, r, s.deps.WebURL+"/console/sso/callback?ticket="+url.QueryEscape(ticket), http.StatusFound)
}

func (s *Service) samlFailure(w http.ResponseWriter, r *http.Request, err error) {
	http.Redirect(w, r, s.deps.WebURL+"/login?sso_error="+url.QueryEscape(err.Error()), http.StatusFound)
}
func samlSubjectConfirmationData(assertion *xmlNode) *xmlNode {
	subject := assertion.firstNS("Subject", samlAssertionNS)
	if subject == nil {
		return nil
	}
	for _, sc := range subject.childrenNS("SubjectConfirmation", samlAssertionNS) {
		if conf := sc.firstNS("SubjectConfirmationData", samlAssertionNS); conf != nil {
			return conf
		}
	}
	return nil
}

func samlAudienceMatches(assertion *xmlNode, entity string) bool {
	conditions := assertion.firstNS("Conditions", samlAssertionNS)
	if conditions == nil {
		return false
	}
	for _, restriction := range conditions.childrenNS("AudienceRestriction", samlAssertionNS) {
		for _, aud := range restriction.childrenNS("Audience", samlAssertionNS) {
			if strings.TrimSpace(aud.text()) == entity {
				return true
			}
		}
	}
	return false
}

func (s *Service) recordSAMLAssertionReplay(ctx context.Context, tenantID, assertionID string, notOnOrAfter time.Time) error {
	now := s.now()
	expiresAt := notOnOrAfter.Add(2 * time.Minute).UTC().Format(time.RFC3339Nano)
	return appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM saml_assertion_replays WHERE expires_at <= ?`), now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO saml_assertion_replays(tenant_id,assertion_id,expires_at,created_at) VALUES(?,?,?,?)`), tenantID, assertionID, expiresAt, now); err != nil {
			return classifyUnique(err, "SAML assertion replay detected")
		}
		return nil
	})
}

func validateSAMLTimes(assertion *xmlNode, now time.Time) (time.Time, error) {
	skew := 2 * time.Minute
	conditions := assertion.firstNS("Conditions", samlAssertionNS)
	if conditions == nil {
		return time.Time{}, errors.New("SAML conditions missing")
	}
	if v := conditions.attr("NotBefore"); v != "" {
		t, err := time.Parse(time.RFC3339Nano, v)
		if err != nil || now.Add(skew).Before(t) {
			return time.Time{}, errors.New("SAML assertion is not yet valid")
		}
	}
	notOnOrAfterRaw := strings.TrimSpace(conditions.attr("NotOnOrAfter"))
	if notOnOrAfterRaw == "" {
		return time.Time{}, errors.New("SAML assertion expiration missing")
	}
	notOnOrAfter, err := time.Parse(time.RFC3339Nano, notOnOrAfterRaw)
	if err != nil || !now.Add(-skew).Before(notOnOrAfter) {
		return time.Time{}, errors.New("SAML assertion expired")
	}
	if conf := samlSubjectConfirmationData(assertion); conf != nil {
		if v := conf.attr("NotOnOrAfter"); v != "" {
			t, parseErr := time.Parse(time.RFC3339Nano, v)
			if parseErr != nil || !now.Add(-skew).Before(t) {
				return time.Time{}, errors.New("SAML subject confirmation expired")
			}
		}
	}
	return notOnOrAfter, nil
}
func samlAttribute(assertion *xmlNode, names ...string) string {
	wanted := map[string]bool{}
	for _, name := range names {
		wanted[strings.ToLower(name)] = true
	}
	checkAttr := func(attr *xmlNode) string {
		if wanted[strings.ToLower(attr.attr("Name"))] {
			if v := attr.firstNS("AttributeValue", samlAssertionNS); v != nil {
				if text := strings.TrimSpace(v.text()); text != "" {
					return text
				}
			}
		}
		return ""
	}
	for _, stmt := range assertion.childrenNS("AttributeStatement", samlAssertionNS) {
		for _, attr := range stmt.childrenNS("Attribute", samlAssertionNS) {
			if v := checkAttr(attr); v != "" {
				return v
			}
		}
	}
	for _, attr := range assertion.childrenNS("Attribute", samlAssertionNS) {
		if v := checkAttr(attr); v != "" {
			return v
		}
	}
	return ""
}
func (s *Service) exchangeSSOTicket(w http.ResponseWriter, r *http.Request) {
	var b struct {
		Ticket string `json:"ticket"`
	}
	if httpx.DecodeJSON(r, &b) != nil {
		httpx.Error(w, 400, "ticket required")
		return
	}
	h := sha256.Sum256([]byte(b.Ticket))
	var id, metaRaw string
	err := appdeps.InTx(r.Context(), s.deps.DB, func(tx *sql.Tx) error {
		if e := tx.QueryRowContext(r.Context(), s.q(`SELECT id,meta_json FROM auth_tokens WHERE token_hash=? AND kind='sso_exchange' AND consumed_at IS NULL AND expires_at>?`), hex.EncodeToString(h[:]), s.now()).Scan(&id, &metaRaw); e != nil {
			return errors.New("invalid ticket")
		}
		res, e := tx.ExecContext(r.Context(), s.q(`UPDATE auth_tokens SET consumed_at=? WHERE id=? AND consumed_at IS NULL`), s.now(), id)
		if e != nil {
			return e
		}
		n, _ := res.RowsAffected()
		if n != 1 {
			return errors.New("ticket already used")
		}
		return nil
	})
	if err != nil {
		httpx.Error(w, 400, err.Error())
		return
	}
	meta := decodeObject(metaRaw)
	httpx.JSON(w, 200, meta)
}
func xmlEscape(v string) string {
	var b strings.Builder
	_ = xml.EscapeText(&b, []byte(v))
	return b.String()
}
