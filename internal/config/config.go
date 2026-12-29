// Package config holds application configuration loaded from flags or environment.
package config

import (
	"fmt"
	"time"

	"github.com/suapapa/concierge/internal/store"
)

const (
	defaultTmpDir        = "./concierge_archive/"
	defaultPort          = "8080"
	defaultTokenPath     = "/secret/token"
	defaultSessionTTL    = 7 * 24 * time.Hour
	defaultSessionMaxTTL = 30 * 24 * time.Hour
	defaultRedirectURL   = "http://localhost:8080/api/v1/auth/callback"
)

// DefaultOIDCScopes are requested during OIDC login when CONCIERGE_OIDC_SCOPES is unset.
func DefaultOIDCScopes() []string {
	return []string{"openid", "email", "profile"}
}

// Config is runtime configuration for the Concierge server.
type Config struct {
	TmpDir     string
	SizeLimit  int
	Port       string
	Release    bool
	TokenPath string

	// DatabaseURL is required: PostgreSQL DSN for sessions, API keys, luggage metadata, and quotas.
	DatabaseURL string
	// LuggageBackfill, when true (e.g. CONCIERGE_LUGGAGE_BACKFILL=1), runs a one-time yaml→DB scan at startup then clears each info.yaml.
	LuggageBackfill bool
	// OIDC authentication (required for HTTP server mode; supports Keycloak, Google, or any OIDC IdP).
	OIDCIssuerURL             string
	OIDCClientID              string
	OIDCClientSecret          string
	OIDCRedirectURL           string
	OIDCScopes                []string
	OIDCProviderName          string
	OIDCEndSessionEnabled     bool
	OIDCPostLogoutRedirectURL string
	// SessionSecret is used for OIDC transaction cookie signing; must be at least 16 bytes.
	SessionSecret string
	// BootstrapAdminEmails: first-time users with these verified emails (lowercased) get role admin.
	BootstrapAdminEmails []string
	// SessionTTL is the rolling idle lifetime of a session cookie/row.
	SessionTTL time.Duration
	// SessionMaxTTL is the absolute maximum lifetime of a session from login time.
	SessionMaxTTL time.Duration
	// SessionSliding extends session expiry on activity up to SessionMaxTTL.
	SessionSliding bool
	// PostLoginRedirect is the path or URL users hit after successful OIDC login (default "/").
	PostLoginRedirect string
	// CookieSecure sets the Secure flag on auth cookies (use true behind HTTPS).
	CookieSecure bool
	// StaticUIDir is the directory with the Vite production bundle (index.html, assets/).
	// When that index.html exists at startup, GET / and client routes serve the React app.
	StaticUIDir string

	// LuggageExpirySweepInterval is how often the server runs a DB-driven expiry sweep (0 disables).
	LuggageExpirySweepInterval time.Duration
	// LuggageExpirySweepOnce, when true, runs sweep rounds until no expired keys remain then exits (no HTTP; for CronJob).
	LuggageExpirySweepOnce bool
	// LuggageExpirySweepBatch caps keys loaded from the database per sweep query / round.
	LuggageExpirySweepBatch int
}

// Validate checks required fields and returns an error if the config is unusable.
func (c *Config) Validate() error {
	if c.TmpDir == "" {
		return fmt.Errorf("tmpDir is required")
	}
	if c.LuggageExpirySweepOnce {
		if c.DatabaseURL == "" {
			return fmt.Errorf("%sDATABASE_URL is required", envPrefix)
		}
		if c.LuggageExpirySweepBatch <= 0 {
			return fmt.Errorf("luggage expiry sweep batch must be positive")
		}
		if c.SizeLimit <= 0 {
			return fmt.Errorf("sizeLimit must be positive")
		}
		if c.LuggageExpirySweepInterval < 0 {
			return fmt.Errorf("luggage expiry sweep interval must not be negative")
		}
		return nil
	}
	if c.SizeLimit <= 0 {
		return fmt.Errorf("sizeLimit must be positive")
	}
	if c.Port == "" {
		return fmt.Errorf("port is required")
	}
	if c.DatabaseURL == "" {
		return fmt.Errorf("%sDATABASE_URL is required", envPrefix)
	}
	if c.LuggageExpirySweepBatch <= 0 {
		return fmt.Errorf("luggage expiry sweep batch must be positive")
	}
	if c.LuggageExpirySweepInterval < 0 {
		return fmt.Errorf("luggage expiry sweep interval must not be negative")
	}
	if c.OIDCIssuerURL == "" || c.OIDCClientID == "" || c.OIDCClientSecret == "" || c.OIDCRedirectURL == "" {
		return fmt.Errorf("%sOIDC_ISSUER_URL, %sOIDC_CLIENT_ID, %sOIDC_CLIENT_SECRET, and %sOIDC_REDIRECT_URL are required", envPrefix, envPrefix, envPrefix, envPrefix)
	}
	if len(c.SessionSecret) < 16 {
		return fmt.Errorf("%sSESSION_SECRET must be at least 16 characters", envPrefix)
	}
	if c.SessionTTL <= 0 {
		return fmt.Errorf("%sSESSION_TTL must be positive", envPrefix)
	}
	if c.SessionMaxTTL < c.SessionTTL {
		return fmt.Errorf("%sSESSION_MAX_TTL must be greater than or equal to %sSESSION_TTL", envPrefix, envPrefix)
	}
	return nil
}

// Default returns baseline defaults before flag parsing overrides them.
func Default() Config {
	return Config{
		TmpDir: defaultTmpDir,
		// Align with store.DefaultMaxSingleFileBytes so min(-l, per-user) does not
		// undercut new-user DB quotas; operators still tighten with -l.
		SizeLimit:         int(store.DefaultMaxSingleFileBytes),
		Port:              defaultPort,
		Release:           false,
		TokenPath:         defaultTokenPath,
		OIDCRedirectURL:   defaultRedirectURL,
		OIDCScopes:        DefaultOIDCScopes(),
		SessionTTL:        defaultSessionTTL,
		SessionMaxTTL:     defaultSessionMaxTTL,
		SessionSliding:    true,
		PostLoginRedirect: "/",
		StaticUIDir:       "fe/dist",

		LuggageExpirySweepInterval: time.Minute,
		LuggageExpirySweepBatch:    500,
	}
}
