package identity

import (
	"context"
	"crypto/rsa"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/golang-jwt/jwt/v5"
)

const (
	clientAssertionType   = "urn:ietf:params:oauth:client-assertion-type:jwt-bearer"
	maxClientAssertionTTL = 10 * time.Minute
	maxJWTReplayEntries   = 4096
)

type rsaJWK struct {
	Kty string `json:"kty"`
	Kid string `json:"kid"`
	Alg string `json:"alg"`
	N   string `json:"n"`
	E   string `json:"e"`
}

func (s *Service) fetchJWKS(ctx context.Context, rawURL string, skipSSRF bool) ([]rsaJWK, error) {
	if !skipSSRF {
		if err := s.assertPublicOAuthURL(ctx, rawURL); err != nil {
			return nil, err
		}
	}
	req, _ := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "Zakura-MCP-OAuth/1.0 (private_key_jwt)")
	resp, err := s.publicOAuthHTTPClient().Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, errors.New("JWKS fetch failed")
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	if err != nil || len(raw) > 1<<20 {
		return nil, errors.New("JWKS response is too large")
	}
	var document struct {
		Keys []rsaJWK `json:"keys"`
	}
	if json.Unmarshal(raw, &document) != nil || len(document.Keys) == 0 {
		return nil, errors.New("JWKS is missing keys")
	}
	return document.Keys, nil
}

func publicKeyFromJWK(jwk rsaJWK) (*rsa.PublicKey, error) {
	if jwk.Kty != "RSA" || jwk.N == "" || jwk.E == "" || jwk.Alg != "" && jwk.Alg != "RS256" {
		return nil, errors.New("JWKS key is not RS256 RSA")
	}
	nBytes, err := base64.RawURLEncoding.DecodeString(jwk.N)
	if err != nil {
		return nil, err
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(jwk.E)
	if err != nil || len(eBytes) == 0 || len(eBytes) > 4 {
		return nil, errors.New("invalid RSA exponent")
	}
	e := 0
	for _, b := range eBytes {
		e = e<<8 | int(b)
	}
	if e < 3 {
		return nil, errors.New("invalid RSA exponent")
	}
	return &rsa.PublicKey{N: new(big.Int).SetBytes(nBytes), E: e}, nil
}

func (s *Service) verifyClientAssertion(ctx context.Context, c oauthClient, assertion, assertionType string) error {
	if assertion == "" {
		return errors.New("private_key_jwt requires client_assertion")
	}
	if assertionType != "" && assertionType != clientAssertionType {
		return errors.New("invalid client_assertion_type")
	}
	doc, err := s.fetchCIMD(ctx, c.ID, false)
	if err != nil || strings.TrimSpace(doc.JWKSURI) == "" {
		return errors.New("client did not provide jwks_uri")
	}
	keys, err := s.fetchJWKS(ctx, doc.JWKSURI, false)
	if err != nil {
		return err
	}
	var header struct {
		Kid string `json:"kid"`
	}
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 {
		return errors.New("client_assertion is not a JWT")
	}
	headerRaw, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil || json.Unmarshal(headerRaw, &header) != nil {
		return errors.New("invalid client_assertion header")
	}
	var chosen *rsa.PublicKey
	for _, candidate := range keys {
		if header.Kid != "" && candidate.Kid != header.Kid {
			continue
		}
		if key, parseErr := publicKeyFromJWK(candidate); parseErr == nil {
			chosen = key
			break
		}
	}
	if chosen == nil {
		return errors.New("matching RSA key not found in JWKS")
	}
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(assertion, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodRS256 {
			return nil, errors.New("client_assertion must use RS256")
		}
		return chosen, nil
	}, jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{"RS256"}), jwt.WithTimeFunc(func() time.Time { return s.deps.Clock() }))
	if err != nil || !token.Valid {
		return errors.New("invalid client_assertion signature or time claims")
	}
	issuer, _ := claims["iss"].(string)
	subject, _ := claims["sub"].(string)
	if issuer != c.ID || subject != c.ID {
		return errors.New("client_assertion iss and sub must equal client_id")
	}
	audiences, err := claims.GetAudience()
	if err != nil {
		return errors.New("client_assertion is missing aud")
	}
	validAudience := false
	for _, audience := range audiences {
		trimmed := strings.TrimRight(audience, "/")
		if trimmed == strings.TrimRight(s.deps.PublicURL+"/token", "/") || trimmed == strings.TrimRight(s.deps.PublicURL+"/oauth/token", "/") {
			validAudience = true
		}
	}
	if !validAudience {
		return errors.New("client_assertion aud must be the token endpoint")
	}
	now := s.deps.Clock().UTC()
	exp, err := claims.GetExpirationTime()
	if err != nil || exp == nil {
		return errors.New("client_assertion is missing exp")
	}
	if exp.Time.Sub(now) > maxClientAssertionTTL {
		return errors.New("client_assertion lifetime exceeds maximum allowed TTL")
	}
	if iat, iatErr := claims.GetIssuedAt(); iatErr == nil && iat != nil {
		if iat.Time.After(now.Add(2 * time.Minute)) {
			return errors.New("client_assertion iat is in the future")
		}
		if exp.Time.Sub(iat.Time) > maxClientAssertionTTL {
			return errors.New("client_assertion lifetime exceeds maximum allowed TTL")
		}
	}
	jti, _ := claims["jti"].(string)
	jti = strings.TrimSpace(jti)
	if jti == "" || len(jti) > 256 {
		return errors.New("client_assertion requires a valid jti")
	}
	if err := s.recordOAuthJWTReplay(ctx, c.ID, jti, exp.Time); err != nil {
		return err
	}
	return nil
}

func (s *Service) recordOAuthJWTReplay(ctx context.Context, clientID, jti string, expiresAt time.Time) error {
	now := s.deps.Clock().UTC()
	if s.deps != nil && s.deps.DB != nil {
		nowStr := now.Format(time.RFC3339Nano)
		expStr := expiresAt.UTC().Format(time.RFC3339Nano)
		return appdeps.InTx(ctx, s.deps.DB, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, s.q(`DELETE FROM oauth_jwt_replays WHERE expires_at <= ?`), nowStr); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, s.q(`INSERT INTO oauth_jwt_replays(client_id,jti,expires_at,created_at) VALUES(?,?,?,?)`), clientID, jti, expStr, nowStr); err != nil {
				return classifyUnique(err, "client_assertion replay detected")
			}
			return nil
		})
	}
	key := clientID + "\x00" + jti
	s.jwtReplayMu.Lock()
	defer s.jwtReplayMu.Unlock()
	if s.jwtReplayCache == nil {
		s.jwtReplayCache = map[string]time.Time{}
	}
	for k, exp := range s.jwtReplayCache {
		if !exp.After(now) {
			delete(s.jwtReplayCache, k)
		}
	}
	if exp, exists := s.jwtReplayCache[key]; exists && exp.After(now) {
		return errors.New("client_assertion replay detected")
	}
	if len(s.jwtReplayCache) >= maxJWTReplayEntries {
		for k := range s.jwtReplayCache {
			delete(s.jwtReplayCache, k)
			if len(s.jwtReplayCache) < maxJWTReplayEntries {
				break
			}
		}
	}
	s.jwtReplayCache[key] = expiresAt
	return nil
}
