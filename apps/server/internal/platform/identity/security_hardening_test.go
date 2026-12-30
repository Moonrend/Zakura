package identity

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	platformdb "github.com/Moonrend/Zakura/apps/server/internal/platform/db"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/migrations"
	"github.com/go-chi/chi/v5"
	wa "github.com/go-webauthn/webauthn/webauthn"
	"github.com/golang-jwt/jwt/v5"
)

func secTestDeps(t *testing.T) *appdeps.Dependencies {
	t.Helper()
	c, err := platformdb.Open(context.Background(), "file:"+filepath.Join(t.TempDir(), "sec.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = c.DB.Close() })
	if err := migrations.Apply(context.Background(), c.DB, c.Dialect, c.Rebind); err != nil {
		t.Fatal(err)
	}
	gdb, err := c.Gorm()
	if err != nil {
		t.Fatal(err)
	}
	var seq atomic.Int64
	now := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	return &appdeps.Dependencies{
		DB:          c.DB,
		Gorm:        gdb,
		Dialect:     c.Dialect,
		Rebind:      c.Rebind,
		Clock:       func() time.Time { return now },
		NewID:       func() string { return fmt.Sprintf("%026d", seq.Add(1)) },
		Secret:      []byte("0123456789abcdef0123456789abcdef"),
		PublicURL:   "https://api.example",
		WebURL:      "https://web.example",
		Edition:     "saas",
		MultiTenant: true,
	}
}

func secCall(t *testing.T, h http.Handler, method, path string, body any, token string) *httptest.ResponseRecorder {
	t.Helper()
	var raw []byte
	if body != nil {
		raw, _ = json.Marshal(body)
	}
	req := httptest.NewRequest(method, path, bytes.NewReader(raw))
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	return rr
}

func secSetupOwner(t *testing.T, r http.Handler, email, tenant string) string {
	t.Helper()
	rr := secCall(t, r, http.MethodPost, "/api/setup", map[string]any{
		"adminEmail": email, "adminPassword": "setup-password-123", "tenantName": tenant,
	}, "")
	if rr.Code != http.StatusOK {
		t.Fatalf("setup failed: %d %s", rr.Code, rr.Body.String())
	}
	var out struct {
		Session string `json:"session"`
	}
	_ = json.Unmarshal(rr.Body.Bytes(), &out)
	return out.Session
}

func TestC04_SCIMCrossTenantLinkingAndEmailVerification(t *testing.T) {
	deps := secTestDeps(t)
	deps.VerifyDomain = func(context.Context, string, string) error { return nil }
	r := chi.NewRouter()
	RegisterRoutes(r, deps)

	ownerA := secSetupOwner(t, r, "owner-a@alpha.example", "Alpha")
	// Create Tenant B and a victim user in Tenant B.
	regVictim := secCall(t, r, http.MethodPost, "/api/auth/register", map[string]any{
		"email": "victim@beta.example", "password": "victim-password-123", "tenantName": "Beta",
	}, "")
	if regVictim.Code != http.StatusCreated {
		t.Fatalf("register victim: %d %s", regVictim.Code, regVictim.Body.String())
	}
	var victimResp struct {
		Session string `json:"session"`
		Tenant  struct{ ID string }
	}
	_ = json.Unmarshal(regVictim.Body.Bytes(), &victimResp)

	// Beta verifies beta.example.
	addBetaDom := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains", map[string]any{"domain": "beta.example"}, victimResp.Session)
	var betaDom struct{ Domain struct{ ID string } }
	_ = json.Unmarshal(addBetaDom.Body.Bytes(), &betaDom)
	if v := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains/"+betaDom.Domain.ID+"/verify", map[string]any{}, victimResp.Session); v.Code != 200 {
		t.Fatalf("verify beta domain: %d %s", v.Code, v.Body.String())
	}

	// Create SCIM token for Alpha (does NOT own beta.example or unverified.example).
	tokResp := secCall(t, r, http.MethodPost, "/api/tenant/identity/scim/tokens", map[string]any{"name": "Alpha SCIM"}, ownerA)
	var alphaSCIM struct{ Token string }
	_ = json.Unmarshal(tokResp.Body.Bytes(), &alphaSCIM)

	// 1) Alpha SCIM cannot link existing victim@beta.example (verified by Beta) -> 403.
	linkBeta := secCall(t, r, http.MethodPost, "/scim/v2/Users", map[string]any{"userName": "victim@beta.example", "externalId": "ext-victim"}, alphaSCIM.Token)
	if linkBeta.Code != http.StatusForbidden {
		t.Fatalf("SCIM linked user in another tenant's verified domain: %d %s", linkBeta.Code, linkBeta.Body.String())
	}

	// 2) Register an unverified-domain user outside Alpha; Alpha SCIM cannot link existing cross-tenant user -> 403.
	regOther := secCall(t, r, http.MethodPost, "/api/auth/register", map[string]any{
		"email": "existing@freelance.example", "password": "freelance-password-123", "tenantName": "Freelance",
	}, "")
	if regOther.Code != http.StatusCreated {
		t.Fatalf("register existing: %d %s", regOther.Code, regOther.Body.String())
	}
	linkExisting := secCall(t, r, http.MethodPost, "/scim/v2/Users", map[string]any{"userName": "existing@freelance.example", "externalId": "ext-existing"}, alphaSCIM.Token)
	if linkExisting.Code != http.StatusForbidden {
		t.Fatalf("SCIM linked pre-existing user from another tenant without verified domain: %d %s", linkExisting.Code, linkExisting.Body.String())
	}

	// 3) Alpha SCIM creating brand-new user in unverified domain sets email_verified_at = NULL.
	newUnverified := secCall(t, r, http.MethodPost, "/scim/v2/Users", map[string]any{"userName": "newbie@unverified.example", "externalId": "ext-new"}, alphaSCIM.Token)
	if newUnverified.Code != http.StatusCreated {
		t.Fatalf("create unverified-domain SCIM user: %d %s", newUnverified.Code, newUnverified.Body.String())
	}
	var newSCIM struct{ ID string }
	_ = json.Unmarshal(newUnverified.Body.Bytes(), &newSCIM)
	var verifiedAt sql.NullString
	if err := deps.DB.QueryRow(`SELECT email_verified_at FROM users WHERE email='newbie@unverified.example'`).Scan(&verifiedAt); err != nil {
		t.Fatal(err)
	}
	if verifiedAt.Valid {
		t.Fatalf("SCIM user in unverified domain got email_verified_at=%q", verifiedAt.String)
	}

	// 4) Alpha verifies alpha.example; updating newbie to alpha.example verifies email, then updating to other.example clears email_verified_at.
	addAlphaDom := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains", map[string]any{"domain": "alpha.example"}, ownerA)
	var alphaDom struct{ Domain struct{ ID string } }
	_ = json.Unmarshal(addAlphaDom.Body.Bytes(), &alphaDom)
	_ = secCall(t, r, http.MethodPost, "/api/tenant/identity/domains/"+alphaDom.Domain.ID+"/verify", map[string]any{}, ownerA)

	toVerified := secCall(t, r, http.MethodPut, "/scim/v2/Users/"+newSCIM.ID, map[string]any{"userName": "newbie@alpha.example", "displayName": "Newbie", "externalId": "ext-new", "active": true}, alphaSCIM.Token)
	if toVerified.Code != http.StatusOK {
		t.Fatalf("update to verified domain: %d %s", toVerified.Code, toVerified.Body.String())
	}
	_ = deps.DB.QueryRow(`SELECT email_verified_at FROM users WHERE email='newbie@alpha.example'`).Scan(&verifiedAt)
	if !verifiedAt.Valid {
		t.Fatal("SCIM update to verified domain did not mark email verified")
	}

	// Changing to Beta's verified domain is blocked (403).
	toBeta := secCall(t, r, http.MethodPut, "/scim/v2/Users/"+newSCIM.ID, map[string]any{"userName": "newbie@beta.example", "displayName": "Newbie", "externalId": "ext-new", "active": true}, alphaSCIM.Token)
	if toBeta.Code != http.StatusForbidden {
		t.Fatalf("SCIM changed email to another tenant's verified domain: %d %s", toBeta.Code, toBeta.Body.String())
	}

	// Changing to unverified domain clears email_verified_at.
	toUnverified := secCall(t, r, http.MethodPut, "/scim/v2/Users/"+newSCIM.ID, map[string]any{"userName": "newbie@random.example", "displayName": "Newbie", "externalId": "ext-new", "active": true}, alphaSCIM.Token)
	if toUnverified.Code != http.StatusOK {
		t.Fatalf("update to unverified domain: %d %s", toUnverified.Code, toUnverified.Body.String())
	}
	_ = deps.DB.QueryRow(`SELECT email_verified_at FROM users WHERE email='newbie@random.example'`).Scan(&verifiedAt)
	if verifiedAt.Valid {
		t.Fatalf("SCIM update to unverified domain left email_verified_at=%q", verifiedAt.String)
	}
}

func signTestSAMLAssertion(t *testing.T, key *rsa.PrivateKey, assertionBody, assertionID string) (string, string) {
	t.Helper()
	unsigned := fmt.Sprintf(`<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="%s">%s</saml:Assertion>`, assertionID, assertionBody)
	node, err := parseXMLDocument([]byte(unsigned))
	if err != nil {
		t.Fatal(err)
	}
	canon, err := canonicalXML(node, nil)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(canon)
	signedInfo := fmt.Sprintf(`<ds:SignedInfo xmlns:ds="http://www.w3.org/2000/09/xmldsig#"><ds:CanonicalizationMethod Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"></ds:CanonicalizationMethod><ds:SignatureMethod Algorithm="http://www.w3.org/2001/04/xmldsig-more#rsa-sha256"></ds:SignatureMethod><ds:Reference URI="#%s"><ds:Transforms><ds:Transform Algorithm="http://www.w3.org/2000/09/xmldsig#enveloped-signature"></ds:Transform><ds:Transform Algorithm="http://www.w3.org/2001/10/xml-exc-c14n#"></ds:Transform></ds:Transforms><ds:DigestMethod Algorithm="http://www.w3.org/2001/04/xmlenc#sha256"></ds:DigestMethod><ds:DigestValue>%s</ds:DigestValue></ds:Reference></ds:SignedInfo>`, assertionID, base64.StdEncoding.EncodeToString(digest[:]))
	siNode, err := parseXMLDocument([]byte(signedInfo))
	if err != nil {
		t.Fatal(err)
	}
	siCanon, err := canonicalXML(siNode, nil)
	if err != nil {
		t.Fatal(err)
	}
	siHash := sha256.Sum256(siCanon)
	sigBytes, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, siHash[:])
	if err != nil {
		t.Fatal(err)
	}
	sig := `<ds:Signature xmlns:ds="http://www.w3.org/2000/09/xmldsig#">` + signedInfo + `<ds:SignatureValue>` + base64.StdEncoding.EncodeToString(sigBytes) + `</ds:SignatureValue></ds:Signature>`
	signedAssertion := fmt.Sprintf(`<saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="%s">%s%s</saml:Assertion>`, assertionID, sig, assertionBody)
	return signedAssertion, sig
}

func TestC05_SAMLXMLDSigHardeningAndReplayProtection(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	certDER, err := x509.CreateCertificate(rand.Reader, &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "IdP"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}, &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "IdP"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
	}, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certDER}))

	body := `<saml:Issuer>https://idp.example</saml:Issuer><saml:Subject><saml:NameID>user@corp.example</saml:NameID></saml:Subject>`
	signedAssertion, sigXML := signTestSAMLAssertion(t, key, body, "_assert1")

	// 1) Duplicate ID rejected.
	dupIDDoc := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_assert1">` + signedAssertion + `</samlp:Response>`
	root, _ := parseXMLDocument([]byte(dupIDDoc))
	if _, err := verifySAMLSignature(root, certPEM); err == nil {
		t.Fatal("duplicate XML ID was accepted")
	}

	// 2) Multiple Signature elements rejected.
	multiSigDoc := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_resp">` + sigXML + signedAssertion + `</samlp:Response>`
	root, _ = parseXMLDocument([]byte(multiSigDoc))
	if _, err := verifySAMLSignature(root, certPEM); err == nil {
		t.Fatal("multiple signatures were accepted")
	}

	// 3) Wrapped signed Assertion inside Extensions (not direct child of Response) rejected.
	wrappedDoc := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_resp"><samlp:Extensions>` + signedAssertion + `</samlp:Extensions></samlp:Response>`
	root, _ = parseXMLDocument([]byte(wrappedDoc))
	if _, err := verifySAMLSignature(root, certPEM); err == nil {
		t.Fatal("XSW wrapped assertion inside Extensions was accepted")
	}

	// 4) Signature child stripped from returned signed node so unsigned ds:Object cannot leak.
	sigWithObject := strings.Replace(sigXML, `</ds:Signature>`, `<ds:Object><saml:NameID xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion">evil@corp.example</saml:NameID></ds:Object></ds:Signature>`, 1)
	objDoc := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_resp"><saml:Assertion xmlns:saml="urn:oasis:names:tc:SAML:2.0:assertion" ID="_assert1">` + sigWithObject + body + `</saml:Assertion></samlp:Response>`
	root, _ = parseXMLDocument([]byte(objDoc))
	verifiedTarget, err := verifySAMLSignature(root, certPEM)
	if err != nil {
		t.Fatalf("valid assertion with ds:Object rejected: %v", err)
	}
	if verifiedTarget.find("Signature") != nil || verifiedTarget.find("Object") != nil {
		t.Fatal("Signature subtree was not removed from verified target")
	}

	// 5) Full SAML ACS test: valid flow works, missing Conditions/NotOnOrAfter fails, replay fails.
	deps := secTestDeps(t)
	deps.VerifyDomain = func(context.Context, string, string) error { return nil }
	r := chi.NewRouter()
	RegisterRoutes(r, deps)
	owner := secSetupOwner(t, r, "admin@corp.example", "Corp")
	domResp := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains", map[string]any{"domain": "corp.example"}, owner)
	var dom struct{ Domain struct{ ID string } }
	_ = json.Unmarshal(domResp.Body.Bytes(), &dom)
	_ = secCall(t, r, http.MethodPost, "/api/tenant/identity/domains/"+dom.Domain.ID+"/verify", map[string]any{}, owner)
	var slug string
	_ = deps.DB.QueryRow(`SELECT slug FROM tenants LIMIT 1`).Scan(&slug)
	cfgResp := secCall(t, r, http.MethodPut, "/api/tenant/identity/sso", map[string]any{
		"protocol": "saml", "enabled": true, "idpEntityId": "https://idp.example",
		"idpSsoUrl": "https://idp.example/sso", "idpCertificate": certPEM, "jitEnabled": true,
	}, owner)
	if cfgResp.Code != 200 {
		t.Fatalf("put saml sso: %d %s", cfgResp.Code, cfgResp.Body.String())
	}

	postACS := func(assertionBody, assertionID string) *httptest.ResponseRecorder {
		start := secCall(t, r, http.MethodPost, "/api/auth/sso/saml/start", map[string]any{"tenantSlug": slug}, "")
		if start.Code != 200 {
			t.Fatalf("start saml: %d %s", start.Code, start.Body.String())
		}
		var started struct {
			URL   string `json:"url"`
			State string `json:"state"`
		}
		_ = json.Unmarshal(start.Body.Bytes(), &started)
		var nonce string
		_ = deps.DB.QueryRow(`SELECT nonce FROM sso_login_states WHERE id=?`, started.State).Scan(&nonce)
		rendered := strings.ReplaceAll(assertionBody, "{{NONCE}}", "_"+nonce)
		signed, _ := signTestSAMLAssertion(t, key, rendered, assertionID)
		doc := `<samlp:Response xmlns:samlp="urn:oasis:names:tc:SAML:2.0:protocol" ID="_resp1"><samlp:Status><samlp:StatusCode Value="urn:oasis:names:tc:SAML:2.0:status:Success"/></samlp:Status>` + signed + `</samlp:Response>`
		form := url.Values{"SAMLResponse": {base64.StdEncoding.EncodeToString([]byte(doc))}, "RelayState": {started.State}}
		req := httptest.NewRequest(http.MethodPost, "/api/auth/sso/saml/"+slug+"/acs", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}

	acsURL := deps.PublicURL + "/api/auth/sso/saml/" + slug + "/acs"
	entity := deps.PublicURL + "/saml/" + slug
	exp := deps.Clock().Add(5 * time.Minute).Format(time.RFC3339)
	validBody := fmt.Sprintf(`<saml:Issuer>https://idp.example</saml:Issuer><saml:Subject><saml:NameID>alice@corp.example</saml:NameID><saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData Recipient="%s" InResponseTo="{{NONCE}}" NotOnOrAfter="%s"/></saml:SubjectConfirmation></saml:Subject><saml:Conditions NotOnOrAfter="%s"><saml:AudienceRestriction><saml:Audience>%s</saml:Audience></saml:AudienceRestriction></saml:Conditions>`, acsURL, exp, exp, entity)

	// Valid assertion succeeds (redirects with ticket).
	first := postACS(validBody, "_unique-assertion-1")
	if first.Code != http.StatusFound || !strings.Contains(first.Header().Get("Location"), "ticket=") {
		t.Fatalf("valid SAML ACS failed: %d loc=%q", first.Code, first.Header().Get("Location"))
	}

	// Replaying the same assertion ID fails with replay error.
	replay := postACS(validBody, "_unique-assertion-1")
	if replay.Code != http.StatusFound || !strings.Contains(replay.Header().Get("Location"), "replay") {
		t.Fatalf("replayed SAML assertion accepted: %d loc=%q", replay.Code, replay.Header().Get("Location"))
	}

	// Missing NotOnOrAfter fails.
	noExpBody := fmt.Sprintf(`<saml:Issuer>https://idp.example</saml:Issuer><saml:Subject><saml:NameID>alice@corp.example</saml:NameID><saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData Recipient="%s" InResponseTo="{{NONCE}}"/></saml:SubjectConfirmation></saml:Subject><saml:Conditions><saml:AudienceRestriction><saml:Audience>%s</saml:Audience></saml:AudienceRestriction></saml:Conditions>`, acsURL, entity)
	noExp := postACS(noExpBody, "_unique-assertion-2")
	if noExp.Code != http.StatusFound || !strings.Contains(noExp.Header().Get("Location"), "sso_error=") {
		t.Fatalf("SAML without NotOnOrAfter accepted: %d loc=%q", noExp.Code, noExp.Header().Get("Location"))
	}

	// Missing Recipient fails.
	noRecipBody := fmt.Sprintf(`<saml:Issuer>https://idp.example</saml:Issuer><saml:Subject><saml:NameID>alice@corp.example</saml:NameID><saml:SubjectConfirmation Method="urn:oasis:names:tc:SAML:2.0:cm:bearer"><saml:SubjectConfirmationData InResponseTo="{{NONCE}}"/></saml:SubjectConfirmation></saml:Subject><saml:Conditions NotOnOrAfter="%s"><saml:AudienceRestriction><saml:Audience>%s</saml:Audience></saml:AudienceRestriction></saml:Conditions>`, exp, entity)
	noRecip := postACS(noRecipBody, "_unique-assertion-3")
	if noRecip.Code != http.StatusFound || !strings.Contains(noRecip.Header().Get("Location"), "sso_error=") {
		t.Fatalf("SAML without Recipient accepted: %d loc=%q", noRecip.Code, noRecip.Header().Get("Location"))
	}
}

func TestC06_OAuthScopeRestrictionAndPrivilegeBoundaries(t *testing.T) {
	deps := secTestDeps(t)
	r := chi.NewRouter()
	RegisterRoutes(r, deps)
	session := secSetupOwner(t, r, "oauth-sec@example.com", "OAuth Sec")

	// Register default (mcp-only) client.
	regMCP := secCall(t, r, http.MethodPost, "/oauth/register", map[string]any{
		"redirect_uris": []string{"http://localhost/cb"}, "token_endpoint_auth_method": "none",
	}, "")
	var mcpClient struct{ ClientID string `json:"client_id"` }
	_ = json.Unmarshal(regMCP.Body.Bytes(), &mcpClient)

	verifier := "oauth-security-test-verifier-long-enough-for-pkce"
	sum := sha256.Sum256([]byte(verifier))
	challenge := base64.RawURLEncoding.EncodeToString(sum[:])

	// MCP-only client CANNOT request `api` scope at consent.
	escalate := secCall(t, r, http.MethodPost, "/api/oauth/consent", map[string]any{
		"clientId": mcpClient.ClientID, "redirectUri": "http://localhost/cb",
		"scope": "mcp api", "codeChallenge": challenge, "codeChallengeMethod": "S256", "approved": true,
	}, session)
	if escalate.Code != http.StatusBadRequest {
		t.Fatalf("mcp-only client escalated to api scope: %d %s", escalate.Code, escalate.Body.String())
	}

	// Register an `api`-authorized client and mint an `api`-scoped OAuth token.
	regAPI := secCall(t, r, http.MethodPost, "/oauth/register", map[string]any{
		"redirect_uris": []string{"http://localhost/cb"}, "token_endpoint_auth_method": "none", "scope": "mcp api openid email profile",
	}, "")
	var apiClient struct{ ClientID string `json:"client_id"` }
	_ = json.Unmarshal(regAPI.Body.Bytes(), &apiClient)
	consent := secCall(t, r, http.MethodPost, "/api/oauth/consent", map[string]any{
		"clientId": apiClient.ClientID, "redirectUri": "http://localhost/cb",
		"scope": "mcp api openid email profile", "codeChallenge": challenge, "codeChallengeMethod": "S256", "approved": true,
	}, session)
	if consent.Code != 200 {
		t.Fatalf("api consent failed: %d %s", consent.Code, consent.Body.String())
	}
	var cBody struct{ RedirectURL string `json:"redirectUrl"` }
	_ = json.Unmarshal(consent.Body.Bytes(), &cBody)
	u, _ := url.Parse(cBody.RedirectURL)
	form := url.Values{
		"grant_type": {"authorization_code"}, "client_id": {apiClient.ClientID},
		"code": {u.Query().Get("code")}, "redirect_uri": {"http://localhost/cb"}, "code_verifier": {verifier},
	}
	tokReq := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(form.Encode()))
	tokReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokRR := httptest.NewRecorder()
	r.ServeHTTP(tokRR, tokReq)
	var tok struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	_ = json.Unmarshal(tokRR.Body.Bytes(), &tok)

	// Even with `api` scope, OAuth token MUST be rejected (403) on sensitive mutations & consent.
	forbiddenEndpoints := []struct {
		method, path string
		body         any
	}{
		{http.MethodPost, "/api/auth/switch-tenant", map[string]any{"tenantId": "t1"}},
		{http.MethodPost, "/api/tenants", map[string]any{"name": "New"}},
		{http.MethodDelete, "/api/tenant/current", nil},
		{http.MethodPost, "/api/oauth/consent", map[string]any{"clientId": apiClient.ClientID}},
		{http.MethodPatch, "/api/me", map[string]any{"name": "Pwned"}},
		{http.MethodPost, "/api/me/password", map[string]any{"currentPassword": "a", "newPassword": "new-password-123"}},
		{http.MethodPost, "/api/me/email", map[string]any{"newEmail": "pwn@example.com"}},
		{http.MethodDelete, "/api/me/sessions/s1", nil},
		{http.MethodPost, "/api/me/sessions/revoke-others", nil},
		{http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": false}},
		{http.MethodPost, "/api/me/mfa/totp/start", map[string]any{}},
		{http.MethodPost, "/api/me/mfa/email/start", map[string]any{}},
		{http.MethodDelete, "/api/me/mfa/webauthn/cred1", nil},
		{http.MethodPatch, "/api/tenant/onboarding", map[string]any{"complete": true}},
		{http.MethodPost, "/api/tenant/onboarding/complete", map[string]any{}},
	}
	for _, tc := range forbiddenEndpoints {
		rr := secCall(t, r, tc.method, tc.path, tc.body, tok.AccessToken)
		if rr.Code != http.StatusForbidden {
			t.Fatalf("OAuth token allowed on %s %s: status=%d body=%s", tc.method, tc.path, rr.Code, rr.Body.String())
		}
	}

	// Refresh token reuse revokes the entire family.
	refreshForm := func(rt string) *httptest.ResponseRecorder {
		v := url.Values{"grant_type": {"refresh_token"}, "client_id": {apiClient.ClientID}, "refresh_token": {rt}}
		req := httptest.NewRequest(http.MethodPost, "/token", strings.NewReader(v.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		return rr
	}
	r1 := refreshForm(tok.RefreshToken)
	if r1.Code != 200 {
		t.Fatalf("first refresh: %d %s", r1.Code, r1.Body.String())
	}
	var tok2 struct{ RefreshToken string `json:"refresh_token"` }
	_ = json.Unmarshal(r1.Body.Bytes(), &tok2)
	// Reuse consumed tok.RefreshToken -> must fail AND revoke tok2.RefreshToken!
	reused := refreshForm(tok.RefreshToken)
	if reused.Code != 400 {
		t.Fatalf("reused refresh token accepted: %d", reused.Code)
	}
	descendant := refreshForm(tok2.RefreshToken)
	if descendant.Code != 400 {
		t.Fatalf("descendant refresh token survived family revocation: %d %s", descendant.Code, descendant.Body.String())
	}
}

func TestH10_H11_CIMDRedirectSSRFReplayAndDomainSquatting(t *testing.T) {
	// 1) CIMD redirectRegistered boolean logic fix & exact matching for non-CIMD.
	chatgpt := oauthClient{ID: "https://chatgpt.com/oauth/client.json", Registration: "cimd", Redirects: `["https://chatgpt.com/connector/oauth/"]`}
	if !redirectRegistered(chatgpt, "https://chatgpt.com/connector/oauth/abc") {
		t.Fatal("valid ChatGPT CIMD redirect rejected")
	}
	if redirectRegistered(chatgpt, "https://evil.example/connector/oauth/abc") {
		t.Fatal("ChatGPT CIMD accepted attacker host")
	}
	evilCIMD := oauthClient{ID: "https://evil.example/oauth/client.json", Registration: "cimd", Redirects: `["https://evil.example/cb"]`}
	if redirectRegistered(evilCIMD, "https://chatgpt.com/connector/oauth/abc") {
		t.Fatal("evil CIMD matched ChatGPT redirect")
	}
	claude := oauthClient{ID: "https://claude.ai/oauth/client.json", Registration: "cimd", Redirects: `["https://claude.ai/api/mcp/auth_callback"]`}
	if !redirectRegistered(claude, "https://claude.ai/api/mcp/auth_callback") || !redirectRegistered(claude, "https://claude.ai/oauth/cb") {
		t.Fatal("valid Claude CIMD redirect rejected")
	}
	if redirectRegistered(claude, "https://evil.example/api/mcp/auth_callback") {
		t.Fatal("Claude CIMD accepted attacker host")
	}
	dyn := oauthClient{ID: "ocl_1", Registration: "dynamic", Redirects: `["https://app.example/cb/"]`}
	if redirectRegistered(dyn, "https://app.example/cb/subpath") {
		t.Fatal("non-CIMD client allowed trailing-slash prefix redirect")
	}
	// Preserve native MCP schemes.
	for _, uri := range []string{"zakurabot://cb", "vscode://cb", "cursor://cb", "vscode-insiders://cb", "http://localhost:8080/cb", "http://127.0.0.1:8080/cb"} {
		if !allowedOAuthRedirect(uri) {
			t.Fatalf("native redirect URI broken: %q", uri)
		}
	}

	// 2) validSSOURL blocks private/loopback in multi-tenant mode and allows loopback only when !MultiTenant && AllowPrivateUpstreams.
	sMT := New(&appdeps.Dependencies{MultiTenant: true, AllowPrivateUpstreams: true})
	if sMT.validSSOURL("http://127.0.0.1:8080") || sMT.validSSOURL("http://localhost:8080") || sMT.validSSOURL("https://169.254.169.254/latest") || sMT.validSSOURL("https://metadata.google.internal") {
		t.Fatal("multi-tenant validSSOURL accepted private/loopback endpoint")
	}
	sST := New(&appdeps.Dependencies{MultiTenant: false, AllowPrivateUpstreams: true})
	if !sST.validSSOURL("http://127.0.0.1:8080") || !sST.validSSOURL("http://localhost:8080") {
		t.Fatal("single-tenant AllowPrivateUpstreams rejected localhost")
	}
	if !sMT.validSSOURL("https://idp.example.com") {
		t.Fatal("valid public HTTPS SSO URL rejected")
	}

	// 3) CIMD cache bounded at maxCIMDCacheEntries.
	clock := time.Date(2026, 12, 17, 12, 0, 0, 0, time.UTC)
	sCache := New(&appdeps.Dependencies{Clock: func() time.Time { return clock }})
	for i := 0; i < maxCIMDCacheEntries+50; i++ {
		sCache.cacheCIMD(fmt.Sprintf("https://c%d.example/client.json", i), cimdDocument{}, time.Hour)
	}
	if len(sCache.cimdCache) > maxCIMDCacheEntries {
		t.Fatalf("cimdCache exceeded cap: %d", len(sCache.cimdCache))
	}

	// 4) private_key_jwt enforces max TTL and JTI single-use replay protection.
	deps := secTestDeps(t)
	privKey, _ := rsa.GenerateKey(rand.Reader, 2048)
	expB64 := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privKey.PublicKey.E)).Bytes())
	modB64 := base64.RawURLEncoding.EncodeToString(privKey.PublicKey.N.Bytes())
	const cID = "https://client.example/oauth/client.json"
	const jwksURI = "https://client.example/oauth/jwks.json"
	docRaw, _ := json.Marshal(map[string]any{"client_id": cID, "redirect_uris": []string{"https://client.example/cb"}, "token_endpoint_auth_methods_supported": []string{"private_key_jwt"}, "jwks_uri": jwksURI})
	jwksRaw, _ := json.Marshal(map[string]any{"keys": []any{map[string]any{"kty": "RSA", "alg": "RS256", "kid": "k1", "n": modB64, "e": expB64}}})
	deps.HTTPClient = &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		body := docRaw
		if req.URL.String() == jwksURI {
			body = jwksRaw
		}
		return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(bytes.NewReader(body)), Request: req}, nil
	})}
	deps.ResolveIPs = func(context.Context, string) ([]net.IP, error) { return []net.IP{net.ParseIP("203.0.113.10")}, nil }
	svc := New(deps)
	cRec := oauthClient{ID: cID, Method: "private_key_jwt", Registration: "cimd"}
	signAssertion := func(expDelta time.Duration, jti string) string {
		claims := jwt.MapClaims{"iss": cID, "sub": cID, "aud": deps.PublicURL + "/token", "iat": deps.Clock().Unix(), "exp": deps.Clock().Add(expDelta).Unix()}
		if jti != "" {
			claims["jti"] = jti
		}
		tok := jwt.NewWithClaims(jwt.SigningMethodRS256, claims)
		tok.Header["kid"] = "k1"
		raw, _ := tok.SignedString(privKey)
		return raw
	}
	if err := svc.verifyClientAssertion(context.Background(), cRec, signAssertion(30*time.Minute, "jti-long"), clientAssertionType); err == nil {
		t.Fatal("client_assertion exceeding max TTL was accepted")
	}
	if err := svc.verifyClientAssertion(context.Background(), cRec, signAssertion(5*time.Minute, ""), clientAssertionType); err == nil {
		t.Fatal("client_assertion without jti was accepted")
	}
	validJWT := signAssertion(5*time.Minute, "jti-once")
	if err := svc.verifyClientAssertion(context.Background(), cRec, validJWT, clientAssertionType); err != nil {
		t.Fatalf("valid client_assertion rejected: %v", err)
	}
	if err := svc.verifyClientAssertion(context.Background(), cRec, validJWT, clientAssertionType); err == nil {
		t.Fatal("replayed client_assertion jti was accepted")
	}

	// 5) Microsoft social profile does not unconditionally mark mail as verified.
	_, msEmail, _, msVerified := normalizeSocialProfile("microsoft", map[string]any{"id": "ms-1", "mail": "victim@corp.example"})
	if msEmail != "victim@corp.example" || msVerified {
		t.Fatalf("microsoft mail marked verified=%v", msVerified)
	}

	// 6) Domain squatting: unverified domain in Tenant A does not block Tenant B from verifying and clearing A's squat row.
	deps.VerifyDomain = func(context.Context, string, string) error { return nil }
	r := chi.NewRouter()
	RegisterRoutes(r, deps)
	ownerA := secSetupOwner(t, r, "squat-a@a.example", "Team A")
	regB := secCall(t, r, http.MethodPost, "/api/auth/register", map[string]any{"email": "owner-b@b.example", "password": "owner-b-password", "tenantName": "Team B"}, "")
	var bResp struct{ Session string }
	_ = json.Unmarshal(regB.Body.Bytes(), &bResp)

	addA := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains", map[string]any{"domain": "acme.example", "joinMode": "auto_join"}, ownerA)
	if addA.Code != 201 {
		t.Fatalf("A add domain: %d %s", addA.Code, addA.Body.String())
	}
	var aDom struct {
		Domain struct {
			ID       string `json:"id"`
			JoinMode string `json:"joinMode"`
		} `json:"domain"`
	}
	_ = json.Unmarshal(addA.Body.Bytes(), &aDom)
	if aDom.Domain.JoinMode != "invite_only" {
		t.Fatalf("addDomain did not force invite_only: %q", aDom.Domain.JoinMode)
	}
	addB := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains", map[string]any{"domain": "acme.example"}, bResp.Session)
	if addB.Code != 201 {
		t.Fatalf("squatted unverified domain blocked Team B: %d %s", addB.Code, addB.Body.String())
	}
	var bDom struct{ Domain struct{ ID string } }
	_ = json.Unmarshal(addB.Body.Bytes(), &bDom)
	verB := secCall(t, r, http.MethodPost, "/api/tenant/identity/domains/"+bDom.Domain.ID+"/verify", map[string]any{}, bResp.Session)
	if verB.Code != 200 {
		t.Fatalf("Team B verify failed: %d %s", verB.Code, verB.Body.String())
	}
	var squatRemaining int
	_ = deps.DB.QueryRow(`SELECT COUNT(*) FROM tenant_domains WHERE id=?`, aDom.Domain.ID).Scan(&squatRemaining)
	if squatRemaining != 0 {
		t.Fatal("competing unverified squat row was not deleted on verifyDomain")
	}
}

func TestH11_MFAEmailGuardAttemptCapAndWebAuthnChallengeMatch(t *testing.T) {
	deps := secTestDeps(t)
	deps.SendTransactionalEmail = func(context.Context, string, string, string, string) error { return nil }
	r := chi.NewRouter()
	RegisterRoutes(r, deps)
	session := secSetupOwner(t, r, "mfa-guard@example.com", "MFA Guard")

	// Enable TOTP + MFA without enabling email MFA.
	startTOTP := secCall(t, r, http.MethodPost, "/api/me/mfa/totp/start", map[string]any{}, session)
	var totpSetup struct{ Secret string }
	_ = json.Unmarshal(startTOTP.Body.Bytes(), &totpSetup)
	code := totpCode(totpSetup.Secret, deps.Clock())
	_ = secCall(t, r, http.MethodPost, "/api/me/mfa/totp/enable", map[string]any{"code": code}, session)
	_ = secCall(t, r, http.MethodPut, "/api/me/mfa/enabled", map[string]any{"enabled": true}, session)

	login := secCall(t, r, http.MethodPost, "/api/auth/login", map[string]any{"email": "mfa-guard@example.com", "password": "setup-password-123"}, "")
	var challenge struct{ Ticket string `json:"mfaTicket"` }
	_ = json.Unmarshal(login.Body.Bytes(), &challenge)

	// 1) sendLoginEmailCode MUST reject when email_mfa_enabled_at IS NULL.
	sendEmail := secCall(t, r, http.MethodPost, "/api/auth/mfa/email/send", map[string]any{"ticket": challenge.Ticket}, "")
	if sendEmail.Code != http.StatusBadRequest {
		t.Fatalf("sendLoginEmailCode allowed when email MFA disabled: %d %s", sendEmail.Code, sendEmail.Body.String())
	}
	// completeMFALogin with emailCode MUST also reject when email_mfa_enabled_at IS NULL.
	completeEmail := secCall(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": challenge.Ticket, "emailCode": "123456"}, "")
	if completeEmail.Code != http.StatusBadRequest {
		t.Fatalf("completeMFALogin accepted emailCode when email MFA disabled: %d %s", completeEmail.Code, completeEmail.Body.String())
	}

	// 2) Failed MFA login attempts invalidate ticket after 5 tries.
	for i := 0; i < 5; i++ {
		bad := secCall(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": challenge.Ticket, "totp": "000000"}, "")
		if bad.Code != http.StatusBadRequest {
			t.Fatalf("attempt %d: %d %s", i+1, bad.Code, bad.Body.String())
		}
	}
	afterCap := secCall(t, r, http.MethodPost, "/api/auth/mfa/complete", map[string]any{"ticket": challenge.Ticket, "totp": code}, "")
	if afterCap.Code != http.StatusBadRequest {
		t.Fatalf("exhausted mfa_login ticket accepted valid TOTP: %d %s", afterCap.Code, afterCap.Body.String())
	}

	// 3) deleteWebAuthnCredential requires verification.
	var uid string
	_ = deps.DB.QueryRow(`SELECT id FROM users WHERE email='mfa-guard@example.com'`).Scan(&uid)
	_, _ = deps.DB.Exec(`INSERT INTO user_webauthn_credentials(id,user_id,name,credential_id,public_key,counter,transports_json,created_at) VALUES('wa-1',?,'Key','c1','{}',0,'[]','2026-12-17T00:00:00Z')`, uid)
	unverifiedDel := secCall(t, r, http.MethodDelete, "/api/me/mfa/webauthn/wa-1", nil, session)
	if unverifiedDel.Code != http.StatusBadRequest {
		t.Fatalf("deleteWebAuthnCredential skipped verification: %d %s", unverifiedDel.Code, unverifiedDel.Body.String())
	}
	// With an authenticator enabled, the password is not enough.
	passwordDel := secCall(t, r, http.MethodDelete, "/api/me/mfa/webauthn/wa-1", map[string]any{"password": "setup-password-123"}, session)
	if passwordDel.Code != http.StatusBadRequest {
		t.Fatalf("deleteWebAuthnCredential accepted password while TOTP is enabled: %d %s", passwordDel.Code, passwordDel.Body.String())
	}
	later := deps.Clock().Add(30 * time.Second)
	deps.Clock = func() time.Time { return later }
	verifiedDel := secCall(t, r, http.MethodDelete, "/api/me/mfa/webauthn/wa-1", map[string]any{"totp": totpCode(totpSetup.Secret, deps.Clock())}, session)
	if verifiedDel.Code != http.StatusOK {
		t.Fatalf("deleteWebAuthnCredential with TOTP failed: %d %s", verifiedDel.Code, verifiedDel.Body.String())
	}

	// 4) Discoverable WebAuthn challenge lookup matches specific challenge without stealing another user's row.
	svc := New(deps)
	_ = svc.saveWebSession(context.Background(), "", "webauthn_passwordless", "", &wa.SessionData{Challenge: "challenge-user-1"})
	_ = svc.saveWebSession(context.Background(), "", "webauthn_passwordless", "", &wa.SessionData{Challenge: "challenge-user-2"})
	got1, err := svc.takeWebSessionByChallenge(context.Background(), "webauthn_passwordless", "", "challenge-user-1")
	if err != nil || got1.Challenge != "challenge-user-1" {
		t.Fatalf("takeWebSessionByChallenge mismatch: %+v err=%v", got1, err)
	}
	got2, err := svc.takeWebSessionByChallenge(context.Background(), "webauthn_passwordless", "", "challenge-user-2")
	if err != nil || got2.Challenge != "challenge-user-2" {
		t.Fatalf("second user challenge stolen or lost: %+v err=%v", got2, err)
	}
}

func TestMedium_SSOSuspendedMembershipPerIPThrottleAndPasswordLength(t *testing.T) {
	deps := secTestDeps(t)
	r := chi.NewRouter()
	RegisterRoutes(r, deps)
	owner := secSetupOwner(t, r, "med-owner@example.com", "Med Team")

	// 1) Password > 72 bytes rejected cleanly (never stores empty hash).
	tooLong := strings.Repeat("a", 73)
	regLong := secCall(t, r, http.MethodPost, "/api/auth/register", map[string]any{
		"email": "long@example.com", "password": tooLong, "tenantName": "Long",
	}, "")
	if regLong.Code != http.StatusBadRequest {
		t.Fatalf("73-byte password accepted on register: %d %s", regLong.Code, regLong.Body.String())
	}
	chgLong := secCall(t, r, http.MethodPost, "/api/me/password", map[string]any{
		"currentPassword": "setup-password-123", "newPassword": tooLong,
	}, owner)
	if chgLong.Code != http.StatusBadRequest {
		t.Fatalf("73-byte password accepted on changePassword: %d %s", chgLong.Code, chgLong.Body.String())
	}

	// 2) SSO login must NOT reactivate suspended membership and must preserve existing owner role.
	var uid, tid string
	_ = deps.DB.QueryRow(`SELECT u.id,m.tenant_id FROM users u JOIN tenant_memberships m ON m.user_id=u.id WHERE u.email='med-owner@example.com'`).Scan(&uid, &tid)
	svc := New(deps)
	cfg := ssoConfig{TenantID: tid, TenantSlug: "med", TenantName: "Med Team", Protocol: "oidc", Issuer: "https://idp.example", ClientID: "cid", JWKSURL: "https://idp.example/jwks", DefaultRole: "member"}
	ident := enterpriseSSOIdentity{Provider: enterpriseSSOProvider(tid, "oidc", cfg.Issuer, cfg.ClientID, cfg.JWKSURL), Subject: "sub-owner"}
	_, _ = deps.DB.Exec(`INSERT INTO oauth_identities(id,provider,provider_user_id,user_id,profile_json,created_at,updated_at) VALUES(?,?,?,?,?,?,?)`, deps.NewID(), ident.Provider, ident.Subject, uid, `{}`, svc.now(), svc.now())

	// Active owner keeps role='owner' (not downgraded to cfg.DefaultRole='member').
	res, err := svc.ssoLoginResult(context.Background(), cfg, ident, "med-owner@example.com", "Owner", "1.2.3.4", "ua", "oidc")
	if err != nil || res["role"] != "owner" {
		t.Fatalf("SSO login did not preserve existing role: res=%v err=%v", res, err)
	}
	// Suspend membership -> SSO login MUST reject and NOT reactivate.
	_, _ = deps.DB.Exec(`UPDATE tenant_memberships SET status='suspended' WHERE tenant_id=? AND user_id=?`, tid, uid)
	if _, err = svc.ssoLoginResult(context.Background(), cfg, ident, "med-owner@example.com", "Owner", "1.2.3.4", "ua", "oidc"); err == nil {
		t.Fatal("SSO login reactivated suspended membership")
	}
	var mStatus string
	_ = deps.DB.QueryRow(`SELECT status FROM tenant_memberships WHERE tenant_id=? AND user_id=?`, tid, uid).Scan(&mStatus)
	if mStatus != "suspended" {
		t.Fatalf("membership status mutated to %q", mStatus)
	}

	// 3) Per-IP login throttling blocks after maxPasswordLoginIPAttempts across distinct emails.
	for i := 0; i < maxPasswordLoginIPAttempts; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(fmt.Sprintf(`{"email":"spray%d@example.com","password":"wrong-password"}`, i)))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr = "198.51.100.77:5555"
		rr := httptest.NewRecorder()
		r.ServeHTTP(rr, req)
		if rr.Code != http.StatusUnauthorized {
			t.Fatalf("spray %d expected 401, got %d", i+1, rr.Code)
		}
	}
	req := httptest.NewRequest(http.MethodPost, "/api/auth/login", strings.NewReader(`{"email":"spray-final@example.com","password":"wrong-password"}`))
	req.Header.Set("Content-Type", "application/json")
	req.RemoteAddr = "198.51.100.77:5555"
	rr := httptest.NewRecorder()
	r.ServeHTTP(rr, req)
	if rr.Code != http.StatusTooManyRequests {
		t.Fatalf("per-IP login throttle did not trigger: %d %s", rr.Code, rr.Body.String())
	}

	// 4) getPersonHandler rejects API key.
	rawKey := "zak_test-person-key"
	keySum := sha256.Sum256([]byte(rawKey))
	_, _ = deps.DB.Exec(`INSERT INTO api_keys(id,tenant_id,name,key_prefix,key_hash,scopes,created_at) VALUES('k-person',?,'k','zak_test',?,'["*"]',?)`, tid, hex.EncodeToString(keySum[:]), svc.now())
	personResp := secCall(t, r, http.MethodGet, "/api/tenant/people/"+uid, nil, rawKey)
	if personResp.Code != http.StatusForbidden {
		t.Fatalf("API key allowed on getPersonHandler: %d %s", personResp.Code, personResp.Body.String())
	}
}
