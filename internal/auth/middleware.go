package auth

import (
	"context"
	"encoding/hex"
	"net/http"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/suapapa/concierge/internal/store"
)

// SessionLookup resolves opaque session cookies to active session info and records activity.
type SessionLookup interface {
	LookupSession(ctx context.Context, rawToken []byte) (*store.SessionInfo, error)
	TouchSession(ctx context.Context, sessionID int64, newExpiresAt time.Time) error
}

// APIKeyLookup resolves Bearer secrets (e.g. `concierge_…`) to a user id and role.
type APIKeyLookup interface {
	LookupAPIKey(ctx context.Context, rawSecret string) (userID int64, role string, err error)
}

// SessionCookieOptions controls cookie flags and sliding expiration behavior.
type SessionCookieOptions struct {
	Secure        bool
	TTL           time.Duration
	Sliding       bool
	TouchInterval time.Duration
}

const defaultTouchInterval = 5 * time.Minute

func (o SessionCookieOptions) touchInterval() time.Duration {
	if o.TouchInterval > 0 {
		return o.TouchInterval
	}
	return defaultTouchInterval
}

// bearerToken returns the trimmed token after "Bearer ", or empty if missing.
func bearerToken(c *gin.Context) string {
	h := c.GetHeader("Authorization")
	if !strings.HasPrefix(h, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(h, "Bearer "))
}

const sessionCookieName = "concierge_session"

// SessionCookieName is the HTTP cookie name for opaque DB-backed sessions.
func SessionCookieName() string { return sessionCookieName }

// SetSessionCookie writes the session cookie with standard security attributes.
func SetSessionCookie(w http.ResponseWriter, rawHex string, maxAgeSeconds int, secure bool) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    rawHex,
		Path:     "/",
		MaxAge:   maxAgeSeconds,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
}

// ClearSessionCookie expires the session cookie on the client.
func ClearSessionCookie(w http.ResponseWriter, secure bool) {
	SetSessionCookie(w, "", -1, secure)
}

// AuthenticateRequest attempts legacy bearer, API key, then session cookie authentication.
// On success, it populates the Gin auth context keys and returns true.
func AuthenticateRequest(c *gin.Context, legacyToken string, sessions SessionLookup, apiKeys APIKeyLookup, opts SessionCookieOptions) bool {
	if t := strings.TrimSpace(legacyToken); t != "" {
		if authz := bearerToken(c); authz == t {
			c.Set(CtxLegacyKey, true)
			c.Set(CtxUserIDKey, int64(0))
			c.Set(CtxRoleKey, RoleAdmin)
			c.Set(CtxAuthMethodKey, AuthMethodLegacy)
			return true
		}
	}
	if apiKeys != nil {
		if authz := bearerToken(c); authz != "" && strings.HasPrefix(authz, "concierge_") {
			uid, role, err := apiKeys.LookupAPIKey(c.Request.Context(), authz)
			if err == nil {
				c.Set(CtxUserIDKey, uid)
				c.Set(CtxRoleKey, role)
				c.Set(CtxAuthMethodKey, AuthMethodAPIKey)
				return true
			}
		}
	}
	if sessions == nil {
		return false
	}
	rawHex, err := c.Cookie(sessionCookieName)
	if err != nil || rawHex == "" {
		return false
	}
	raw, err := hex.DecodeString(rawHex)
	if err != nil || len(raw) == 0 {
		return false
	}
	info, err := sessions.LookupSession(c.Request.Context(), raw)
	if err != nil || info == nil {
		return false
	}
	c.Set(CtxUserIDKey, info.UserID)
	c.Set(CtxRoleKey, info.Role)
	c.Set(CtxSessionIDKey, info.SessionID)
	c.Set(CtxAuthMethodKey, AuthMethodSession)

	now := time.Now().UTC()
	if now.Sub(info.LastUsedAt) >= opts.touchInterval() {
		newExp := info.ExpiresAt
		if opts.Sliding && opts.TTL > 0 {
			cand := now.Add(opts.TTL)
			if cand.After(info.AbsoluteExpiresAt) {
				cand = info.AbsoluteExpiresAt
			}
			if cand.After(newExp) {
				newExp = cand
			}
		}
		_ = sessions.TouchSession(c.Request.Context(), info.SessionID, newExp)
		if newExp.After(info.ExpiresAt) {
			maxAge := int(time.Until(newExp).Seconds())
			if maxAge > 0 {
				SetSessionCookie(c.Writer, rawHex, maxAge, opts.Secure)
			}
		}
	}
	return true
}

// RequireUserOrLegacy requires a valid session cookie, user API key (`Authorization: Bearer concierge_…`), or matching legacy Bearer token.
func RequireUserOrLegacy(legacyToken string, sessions SessionLookup, apiKeys APIKeyLookup, opts SessionCookieOptions) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !AuthenticateRequest(c, legacyToken, sessions, apiKeys, opts) {
			c.JSON(http.StatusUnauthorized, gin.H{"error": "Unauthorized"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// RequireAdmin must run after RequireUserOrLegacy. Legacy bearer counts as admin.
func RequireAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		role, _ := c.Get(CtxRoleKey)
		rs, _ := role.(string)
		if rs != RoleAdmin {
			c.JSON(http.StatusForbidden, gin.H{"error": "Forbidden"})
			c.Abort()
			return
		}
		c.Next()
	}
}

// IsLegacyBearer reports whether the request was authorized via the static token file.
func IsLegacyBearer(c *gin.Context) bool {
	v, ok := c.Get(CtxLegacyKey)
	return ok && v.(bool)
}

// UserID returns the authenticated user id (0 for legacy bearer uploads).
func UserID(c *gin.Context) (int64, bool) {
	v, ok := c.Get(CtxUserIDKey)
	if !ok {
		return 0, false
	}
	id, ok := v.(int64)
	return id, ok
}

// Role returns the authenticated role.
func Role(c *gin.Context) (string, bool) {
	v, ok := c.Get(CtxRoleKey)
	if !ok {
		return "", false
	}
	s, ok := v.(string)
	return s, ok
}

// SessionID returns the active DB session id when authenticated via session cookie.
func SessionID(c *gin.Context) (int64, bool) {
	v, ok := c.Get(CtxSessionIDKey)
	if !ok {
		return 0, false
	}
	id, ok := v.(int64)
	return id, ok
}

// AuthMethod returns how the request was authenticated ("legacy", "api_key", or "session").
func AuthMethod(c *gin.Context) string {
	v, ok := c.Get(CtxAuthMethodKey)
	if !ok {
		return ""
	}
	s, _ := v.(string)
	return s
}
