package httpx

import (
	"context"
	"crypto/ed25519"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/Moonrend/Zakura/apps/server/internal/platform/appdeps"
	"github.com/Moonrend/Zakura/apps/server/internal/platform/perm"
	"github.com/go-chi/chi/v5"
	"github.com/golang-jwt/jwt/v5"
)

const maxJSONBody = 2 << 20

type Principal struct {
	UserID          string    `json:"userId"`
	TenantID        string    `json:"tenantId"`
	Email           string    `json:"email"`
	Role            string    `json:"role"`
	SessionID       string    `json:"sid"`
	IsPlatformAdmin bool      `json:"isPlatformAdmin"`
	APIKey          bool      `json:"apiKey"`
	APIKeyID        string    `json:"-"`
	AgentID         string    `json:"-"`
	SpaceID         string    `json:"-"`
	APIKeyScopes    string    `json:"-"`
	OAuth           bool      `json:"-"`
	OAuthScope      string    `json:"-"`
	OAuthExpiresAt  time.Time `json:"-"`
	// Permissions is loaded with the membership role: for API keys from the
	// creating user, for OAuth from the signing user. Principals built in code
	// without LoadPermissions have none.
	Permissions perm.Set `json:"-"`
}

// Can reports whether the principal holds a tenant permission (perm package).
// Owners, admins and platform admins hold every permission; API keys hold
// what their creator holds (Permissions), never the key's own role.
func (p Principal) Can(key string) bool {
	if !p.APIKey && perm.AllRoles(p.Role, p.IsPlatformAdmin) {
		return perm.Known(key)
	}
	return p.Permissions.Has(key)
}

// PermissionDenied writes the 403 answer for a missing tenant permission.
func PermissionDenied(w http.ResponseWriter, key string) {
	label := key
	if d, ok := perm.Lookup(key); ok {
		label = d.Label
	}
	JSON(w, http.StatusForbidden, map[string]any{"code": "permission_denied", "permission": key, "error": PermissionDeniedMessage(label)})
}

// PermissionDeniedMessage is the user-facing text for a missing permission.
func PermissionDeniedMessage(label string) string {
	return "你没有「" + label + "」权限，请联系管理员。"
}

// RequirePermission is the route-level form of Principal.Can.
func RequirePermission(key string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				Error(w, 401, "unauthorized")
				return
			}
			if !p.Can(key) {
				PermissionDenied(w, key)
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// LoadPermissions returns a user's role and effective permissions in a tenant.
// Inactive users, memberships or tenants get no permissions.
func LoadPermissions(ctx context.Context, deps *appdeps.Dependencies, tenantID, userID string) (string, perm.Set, error) {
	var role, defaults, overrides string
	var admin bool
	err := deps.DB.QueryRowContext(ctx, deps.Rebind(`SELECT m.role,u.is_platform_admin,t.member_permissions_json,m.permission_overrides_json
		FROM tenant_memberships m JOIN users u ON u.id=m.user_id JOIN tenants t ON t.id=m.tenant_id
		WHERE m.tenant_id=? AND m.user_id=? AND m.status='active' AND u.status='active' AND t.status='active'`), tenantID, userID).Scan(&role, &admin, &defaults, &overrides)
	if err != nil {
		return "", 0, err
	}
	return role, perm.Effective(role, admin, defaults, overrides), nil
}

// WithLoadedPermissions fills Permissions for a principal built in code (tool
// runs, background delivery) from its acting user. Without a user it has none.
func WithLoadedPermissions(ctx context.Context, deps *appdeps.Dependencies, p Principal) Principal {
	p.Permissions = 0
	if p.UserID == "" || p.TenantID == "" {
		return p
	}
	if _, set, err := LoadPermissions(ctx, deps, p.TenantID, p.UserID); err == nil {
		p.Permissions = set
	}
	return p
}

// APIKeyPermissions loads what an API key may do now (apiKeyGrant). Scopes
// are checked separately.
func APIKeyPermissions(ctx context.Context, deps *appdeps.Dependencies, tenantID, keyID string) perm.Set {
	var g apiKeyGrant
	err := deps.DB.QueryRowContext(ctx, deps.Rebind(`SELECT `+apiKeyGrantColumns+` `+apiKeyGrantJoins+` WHERE k.id=? AND k.tenant_id=?`), keyID, tenantID).Scan(g.dest()...)
	if err != nil {
		return 0
	}
	return g.permissions()
}

// An API key acts in one of two permission groups. A key bound to an Agent
// (or minted by one: permission_agent_id) acts in that Agent's group: the
// team's Agent defaults plus the Agent's overrides, never its creator's.
// Any other key holds what its creator holds now; keys without a recorded
// creator act with the member defaults, keys of a removed or suspended
// creator hold nothing.
const apiKeyGrantColumns = `COALESCE(k.user_id,''),COALESCE(NULLIF(k.permission_agent_id,''),NULLIF(k.agent_id,''),''),t.member_permissions_json,t.agent_permissions_json,m.role,m.status,m.permission_overrides_json,u.status,u.is_platform_admin,ag.id,ag.permission_overrides_json`

const apiKeyGrantJoins = `FROM api_keys k JOIN tenants t ON t.id=k.tenant_id
	LEFT JOIN tenant_memberships m ON m.tenant_id=k.tenant_id AND m.user_id=k.user_id
	LEFT JOIN users u ON u.id=k.user_id
	LEFT JOIN agents ag ON ag.tenant_id=k.tenant_id AND ag.id=COALESCE(NULLIF(k.permission_agent_id,''),NULLIF(k.agent_id,''))`

type apiKeyGrant struct {
	creator, group, memberDefaults, agentDefaults                   string
	role, membershipStatus, overrides, userStatus, agent, agentRule sql.NullString
	admin                                                           sql.NullBool
}

func (g *apiKeyGrant) dest() []any {
	return []any{&g.creator, &g.group, &g.memberDefaults, &g.agentDefaults, &g.role, &g.membershipStatus, &g.overrides, &g.userStatus, &g.admin, &g.agent, &g.agentRule}
}

func (g apiKeyGrant) permissions() perm.Set {
	if g.group != "" {
		if !g.agent.Valid {
			return 0
		}
		return perm.EffectiveAgent(g.agentDefaults, g.agentRule.String)
	}
	if g.creator == "" {
		return perm.MemberDefaults(g.memberDefaults)
	}
	if g.membershipStatus.String != "active" || g.userStatus.String != "active" {
		return 0
	}
	return perm.Effective(g.role.String, g.admin.Bool, g.memberDefaults, g.overrides.String)
}

func (p Principal) IsResourceBound() bool {
	return (p.APIKey || p.OAuth) && (p.SpaceID != "" || p.AgentID != "")
}

func (p Principal) IsAgentBound() bool {
	return (p.APIKey || p.OAuth) && p.AgentID != ""
}

type principalKey struct{}

func WithPrincipal(ctx context.Context, p Principal) context.Context {
	return context.WithValue(ctx, principalKey{}, p)
}
func PrincipalFrom(ctx context.Context) (Principal, bool) {
	p, ok := ctx.Value(principalKey{}).(Principal)
	return p, ok
}
func Param(r *http.Request, name string) string { return chi.URLParam(r, name) }

func JSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

func Error(w http.ResponseWriter, status int, message string) {
	JSON(w, status, map[string]any{"error": message})
}

func DecodeJSON(r *http.Request, dst any) error {
	r.Body = http.MaxBytesReader(nil, r.Body, maxJSONBody)
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		if err == nil {
			return errors.New("request body must contain one JSON value")
		}
		return err
	}
	return nil
}

func Auth(deps *appdeps.Dependencies) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			deny := func(status int, message string) {
				if r.URL.Path == "/v1/messages" || r.URL.Path == "/v1/messages/count_tokens" {
					typ := "authentication_error"
					if status == http.StatusForbidden {
						typ = "permission_error"
					}
					JSON(w, status, map[string]any{"type": "error", "error": map[string]any{"type": typ, "message": message}})
					return
				}
				Error(w, status, message)
			}
			raw := bearerToken(r.Header.Get("Authorization"))
			if raw == "" && (r.URL.Path == "/v1/messages" || r.URL.Path == "/v1/messages/count_tokens" || r.URL.Path == "/v1/models") {
				raw = r.Header.Get("x-api-key")
			}
			if raw == "" {
				deny(http.StatusUnauthorized, "unauthorized")
				return
			}
			p, err := authenticate(r.Context(), deps, raw)
			if err != nil {
				deny(http.StatusUnauthorized, "unauthorized")
				return
			}
			if p.OAuth && !oauthScopeAllows(p.OAuthScope, r.URL.Path) {
				deny(http.StatusForbidden, "insufficient_scope")
				return
			}
			if p.APIKey && strings.HasPrefix(r.URL.Path, "/api/") && !apiKeyAllows(p.APIKeyScopes, "api") {
				deny(http.StatusForbidden, "insufficient_scope")
				return
			}
			next.ServeHTTP(w, r.WithContext(WithPrincipal(r.Context(), p)))
		})
	}
}

func OptionalAuth(deps *appdeps.Dependencies) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			raw := bearerToken(r.Header.Get("Authorization"))
			if raw == "" {
				next.ServeHTTP(w, r)
				return
			}
			if p, err := authenticate(r.Context(), deps, raw); err == nil && (!p.OAuth || oauthScopeAllows(p.OAuthScope, r.URL.Path)) {
				r = r.WithContext(WithPrincipal(r.Context(), p))
			}
			next.ServeHTTP(w, r)
		})
	}
}

func RequireRole(roles ...string) func(http.Handler) http.Handler {
	allowed := map[string]bool{}
	for _, role := range roles {
		allowed[role] = true
	}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			p, ok := PrincipalFrom(r.Context())
			if !ok {
				Error(w, 401, "unauthorized")
				return
			}
			if !allowed[p.Role] && !p.IsPlatformAdmin {
				Error(w, 403, "forbidden")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func RequirePlatformAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p, ok := PrincipalFrom(r.Context())
		if !ok {
			Error(w, 401, "unauthorized")
			return
		}
		if !p.IsPlatformAdmin {
			Error(w, 403, "Platform admin only")
			return
		}
		next.ServeHTTP(w, r)
	})
}

func bearerToken(v string) string {
	parts := strings.Fields(v)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		return ""
	}
	return parts[1]
}

func AuthenticateToken(ctx context.Context, deps *appdeps.Dependencies, raw string) (Principal, error) {
	return authenticate(ctx, deps, raw)
}

func APIKeyHasScope(raw, expected string) bool {
	return apiKeyAllows(raw, expected)
}

func OAuthScopeAllowsPath(scope, path string) bool {
	return oauthScopeAllows(scope, path)
}

func authenticate(ctx context.Context, deps *appdeps.Dependencies, raw string) (Principal, error) {
	if strings.HasPrefix(raw, "zak_") || strings.HasPrefix(raw, "zk_") {
		h := sha256.Sum256([]byte(raw))
		p := Principal{UserID: "api-key", Role: "api_key", APIKey: true}
		var g apiKeyGrant
		err := deps.DB.QueryRowContext(ctx, deps.Rebind(`SELECT k.id,k.tenant_id,k.name,COALESCE(k.agent_id,''),k.scopes,COALESCE(k.space_id,''),`+apiKeyGrantColumns+`
			`+apiKeyGrantJoins+`
			WHERE k.key_hash=? AND k.revoked_at IS NULL AND t.status='active' AND (k.expires_at IS NULL OR k.expires_at>?)`), hex.EncodeToString(h[:]), deps.Clock().UTC().Format(time.RFC3339Nano)).Scan(append([]any{&p.APIKeyID, &p.TenantID, &p.Email, &p.AgentID, &p.APIKeyScopes, &p.SpaceID}, g.dest()...)...)
		if err != nil {
			return Principal{}, err
		}
		p.Permissions = g.permissions()
		_, _ = deps.DB.ExecContext(ctx, deps.Rebind(`UPDATE api_keys SET last_used_at=? WHERE id=?`), deps.Clock().UTC().Format(time.RFC3339Nano), p.APIKeyID)
		return p, nil
	}
	// OAuth 2.1 access tokens are EdDSA JWTs derived from the same server secret
	// as the authorization server key. They act as the signing user, but only
	// the `api` scope may reach ordinary APIs (`mcp` is sufficient for /mcp).
	if p, err := AuthenticateOAuthAccess(ctx, deps, raw); err == nil {
		return p, nil
	}
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		if t.Method != jwt.SigningMethodHS256 {
			return nil, errors.New("invalid signing method")
		}
		return deps.Secret, nil
	}, jwt.WithExpirationRequired(), jwt.WithIssuedAt(), jwt.WithValidMethods([]string{"HS256"}))
	if err != nil || !token.Valid {
		return Principal{}, errors.New("invalid token")
	}
	stringClaim := func(k string) string { v, _ := claims[k].(string); return v }
	p := Principal{UserID: stringClaim("sub"), TenantID: stringClaim("tenantId"), Email: stringClaim("email"), Role: stringClaim("role"), SessionID: stringClaim("sid")}
	admin, _ := claims["isPlatformAdmin"].(bool)
	p.IsPlatformAdmin = admin
	if p.UserID == "" || p.TenantID == "" || p.SessionID == "" {
		return Principal{}, errors.New("missing claims")
	}
	h := sha256.Sum256([]byte(raw))
	var dbUser, dbTenant, userStatus, tenantStatus, membershipStatus, dbRole, dbEmail, defaults, overrides string
	var dbAdmin bool
	err = deps.DB.QueryRowContext(ctx, deps.Rebind(`SELECT s.user_id,s.tenant_id,u.status,t.status,m.status,m.role,u.email,u.is_platform_admin,t.member_permissions_json,m.permission_overrides_json
		FROM user_sessions s
		JOIN users u ON u.id=s.user_id
		JOIN tenants t ON t.id=s.tenant_id
		JOIN tenant_memberships m ON m.tenant_id=s.tenant_id AND m.user_id=s.user_id
		WHERE s.id=? AND (s.token_hash=? OR s.token_hash IS NULL) AND s.revoked_at IS NULL AND s.expires_at>?`), p.SessionID, hex.EncodeToString(h[:]), deps.Clock().UTC().Format(time.RFC3339Nano)).Scan(&dbUser, &dbTenant, &userStatus, &tenantStatus, &membershipStatus, &dbRole, &dbEmail, &dbAdmin, &defaults, &overrides)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Principal{}, errors.New("revoked session")
		}
		return Principal{}, err
	}
	if dbUser != p.UserID || dbTenant != p.TenantID || userStatus != "active" || tenantStatus != "active" || membershipStatus != "active" {
		return Principal{}, errors.New("inactive principal")
	}
	p.IsPlatformAdmin = dbAdmin
	p.Role = dbRole
	p.Email = dbEmail
	p.Permissions = perm.Effective(dbRole, dbAdmin, defaults, overrides)
	return p, nil
}

func AuthenticateOAuthAccess(ctx context.Context, deps *appdeps.Dependencies, raw string) (Principal, error) {
	claims := jwt.MapClaims{}
	token, err := jwt.ParseWithClaims(raw, claims, func(t *jwt.Token) (any, error) {
		switch t.Method {
		case jwt.SigningMethodRS256:
			if deps.OAuthPublicKey == nil {
				return nil, errors.New("OAuth signing key unavailable")
			}
			return deps.OAuthPublicKey(ctx)
		case jwt.SigningMethodEdDSA:
			// Read-only compatibility for access tokens issued by early Go builds.
			seed := sha256.Sum256(append(append([]byte{}, deps.Secret...), []byte("zakura-oauth-eddsa-v1")...))
			return ed25519.NewKeyFromSeed(seed[:]).Public().(ed25519.PublicKey), nil
		default:
			return nil, errors.New("invalid signing method")
		}
	}, jwt.WithIssuer(deps.PublicURL), jwt.WithExpirationRequired(), jwt.WithValidMethods([]string{"RS256", "EdDSA"}), jwt.WithTimeFunc(func() time.Time { return deps.Clock() }))
	if err != nil || !token.Valid {
		return Principal{}, errors.New("invalid OAuth access token")
	}
	stringClaim := func(name string) string {
		value, _ := claims[name].(string)
		return value
	}
	tenantID := stringClaim("tid")
	if tenantID == "" {
		tenantID = stringClaim("tenantId")
	}
	expiresAt, err := claims.GetExpirationTime()
	if err != nil || expiresAt == nil {
		return Principal{}, errors.New("invalid OAuth access token expiry")
	}
	p := Principal{UserID: stringClaim("sub"), TenantID: tenantID, AgentID: stringClaim("aid"), OAuthScope: stringClaim("scope"), OAuth: true, OAuthExpiresAt: expiresAt.Time}
	if p.UserID == "" || p.TenantID == "" {
		return Principal{}, errors.New("invalid OAuth principal")
	}
	resource := stringClaim("resource")
	spaceID := stringClaim("spaceId")
	for _, name := range []string{"aid", "spaceId", "resource"} {
		if value := claims[name]; value != nil {
			if _, ok := value.(string); !ok {
				return Principal{}, errors.New("invalid OAuth resource claims")
			}
		}
	}
	binding, err := ResolveOAuthMCPResource(ctx, deps, deps.DB, p.TenantID, resource, p.AgentID, spaceID)
	if err != nil || spaceID != "" && (resource == "" || spaceID != binding.SpaceID) {
		return Principal{}, errors.New("invalid OAuth resource binding")
	}
	if resource != "" {
		audiences, err := claims.GetAudience()
		if err != nil || len(audiences) != 1 || audiences[0] != resource {
			return Principal{}, errors.New("invalid OAuth resource audience")
		}
	}
	p.SpaceID, p.AgentID = binding.SpaceID, binding.AgentID
	var userStatus, tenantStatus, membershipStatus, defaults, overrides string
	err = deps.DB.QueryRowContext(ctx, deps.Rebind(`SELECT u.email,u.is_platform_admin,u.status,t.status,m.role,m.status,t.member_permissions_json,m.permission_overrides_json
		FROM users u JOIN tenant_memberships m ON m.user_id=u.id AND m.tenant_id=? JOIN tenants t ON t.id=m.tenant_id WHERE u.id=?`), p.TenantID, p.UserID).
		Scan(&p.Email, &p.IsPlatformAdmin, &userStatus, &tenantStatus, &p.Role, &membershipStatus, &defaults, &overrides)
	if err != nil || userStatus != "active" || tenantStatus != "active" || membershipStatus != "active" {
		return Principal{}, errors.New("inactive OAuth principal")
	}
	p.Permissions = perm.Effective(p.Role, p.IsPlatformAdmin, defaults, overrides)
	return p, nil
}

func oauthScopeAllows(scope, path string) bool {
	wantsMCP := path == "/mcp" || strings.HasPrefix(path, "/mcp/")
	for _, item := range strings.Fields(scope) {
		if item == "api" || (wantsMCP && item == "mcp") {
			return true
		}
	}
	return false
}

func apiKeyAllows(raw, expected string) bool {
	var scopes []string
	if json.Unmarshal([]byte(raw), &scopes) != nil {
		return false
	}
	for _, scope := range scopes {
		if scope == "*" || scope == expected {
			return true
		}
	}
	return false
}
