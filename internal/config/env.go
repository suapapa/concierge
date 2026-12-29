package config

import (
	"os"
	"strconv"
	"strings"
	"time"
)

const envPrefix = "CONCIERGE_"

// ApplyEnv overlays environment variables onto cfg (call after flag.Parse).
func (c *Config) ApplyEnv() {
	if v := os.Getenv(envPrefix + "TMP_DIR"); v != "" {
		c.TmpDir = v
	}
	if v := os.Getenv(envPrefix + "TOKEN_PATH"); v != "" {
		c.TokenPath = v
	}
	if v := os.Getenv(envPrefix + "DATABASE_URL"); v != "" {
		c.DatabaseURL = v
	}
	if v := os.Getenv(envPrefix + "LUGGAGE_BACKFILL"); v != "" {
		c.LuggageBackfill = parseTruthyEnv(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_ISSUER_URL"); v != "" {
		c.OIDCIssuerURL = strings.TrimSpace(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_CLIENT_ID"); v != "" {
		c.OIDCClientID = strings.TrimSpace(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_CLIENT_SECRET"); v != "" {
		c.OIDCClientSecret = strings.TrimSpace(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_REDIRECT_URL"); v != "" {
		c.OIDCRedirectURL = strings.TrimSpace(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_SCOPES"); v != "" {
		c.OIDCScopes = parseScopeList(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_PROVIDER_NAME"); v != "" {
		c.OIDCProviderName = strings.TrimSpace(v)
	}
	if v := os.Getenv(envPrefix + "OIDC_END_SESSION"); v != "" {
		if b, ok := parseBoolEnv(v); ok {
			c.OIDCEndSessionEnabled = b
		}
	}
	if v := os.Getenv(envPrefix + "OIDC_POST_LOGOUT_REDIRECT_URL"); v != "" {
		c.OIDCPostLogoutRedirectURL = strings.TrimSpace(v)
	}

	// Legacy Google OAuth env fallbacks.
	if c.OIDCClientID == "" {
		if v := strings.TrimSpace(os.Getenv(envPrefix + "GOOGLE_CLIENT_ID")); v != "" {
			c.OIDCClientID = v
			if c.OIDCIssuerURL == "" {
				c.OIDCIssuerURL = "https://accounts.google.com"
			}
			if c.OIDCProviderName == "" {
				c.OIDCProviderName = "Google"
			}
		}
	}
	if c.OIDCClientSecret == "" {
		if v := strings.TrimSpace(os.Getenv(envPrefix + "GOOGLE_CLIENT_SECRET")); v != "" {
			c.OIDCClientSecret = v
		}
	}
	if os.Getenv(envPrefix+"OIDC_REDIRECT_URL") == "" {
		if v := strings.TrimSpace(os.Getenv(envPrefix + "OAUTH_REDIRECT_URL")); v != "" {
			c.OIDCRedirectURL = v
		}
	}

	if v := os.Getenv(envPrefix + "SESSION_SECRET"); v != "" {
		c.SessionSecret = v
	}
	if v := os.Getenv(envPrefix + "BOOTSTRAP_ADMIN_EMAILS"); v != "" {
		c.BootstrapAdminEmails = parseEmailList(v)
	}
	sessionMaxExplicit := false
	if v := os.Getenv(envPrefix + "SESSION_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.SessionTTL = d
		}
	}
	if v := os.Getenv(envPrefix + "SESSION_MAX_TTL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil && d > 0 {
			c.SessionMaxTTL = d
			sessionMaxExplicit = true
		}
	}
	if !sessionMaxExplicit && c.SessionTTL > c.SessionMaxTTL {
		c.SessionMaxTTL = c.SessionTTL
	}
	if v := os.Getenv(envPrefix + "SESSION_SLIDING"); v != "" {
		if b, ok := parseBoolEnv(v); ok {
			c.SessionSliding = b
		}
	}
	if v := os.Getenv(envPrefix + "POST_LOGIN_REDIRECT"); v != "" {
		c.PostLoginRedirect = v
	}
	if v := os.Getenv(envPrefix + "COOKIE_SECURE"); v != "" {
		if b, ok := parseBoolEnv(v); ok {
			c.CookieSecure = b
		}
	}
	if v := os.Getenv(envPrefix + "STATIC_UI_DIR"); v != "" {
		c.StaticUIDir = v
	}
	if v := os.Getenv(envPrefix + "LUGGAGE_EXPIRY_SWEEP_INTERVAL"); v != "" {
		if d, err := time.ParseDuration(v); err == nil {
			c.LuggageExpirySweepInterval = d
		}
	}
	if v := os.Getenv(envPrefix + "LUGGAGE_EXPIRY_SWEEP_ONCE"); v != "" {
		c.LuggageExpirySweepOnce = parseTruthyEnv(v)
	}
	if v := os.Getenv(envPrefix + "LUGGAGE_EXPIRY_SWEEP_BATCH"); v != "" {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n > 0 {
			c.LuggageExpirySweepBatch = n
		}
	}
}

func parseTruthyEnv(s string) bool {
	b, ok := parseBoolEnv(s)
	return ok && b
}

func parseBoolEnv(s string) (bool, bool) {
	switch strings.TrimSpace(strings.ToLower(s)) {
	case "1", "true", "yes":
		return true, true
	case "0", "false", "no":
		return false, true
	default:
		return false, false
	}
}

func parseScopeList(s string) []string {
	parts := strings.FieldsFunc(s, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t'
	})
	seen := make(map[string]struct{}, len(parts)+1)
	out := make([]string, 0, len(parts)+1)
	hasOpenID := false
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p == "" {
			continue
		}
		if _, dup := seen[p]; dup {
			continue
		}
		seen[p] = struct{}{}
		if p == "openid" {
			hasOpenID = true
		}
		out = append(out, p)
	}
	if !hasOpenID {
		out = append([]string{"openid"}, out...)
	}
	return out
}

func parseEmailList(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		p = strings.TrimSpace(strings.ToLower(p))
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
