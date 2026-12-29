package config

import (
	"reflect"
	"testing"
	"time"
)

func TestApplyEnv_OIDCAndSessionPolicy(t *testing.T) {
	t.Setenv("CONCIERGE_DATABASE_URL", "postgres://u:p@localhost/db")
	t.Setenv("CONCIERGE_OIDC_ISSUER_URL", " https://kc.example.com/realms/demo ")
	t.Setenv("CONCIERGE_OIDC_CLIENT_ID", "concierge-web")
	t.Setenv("CONCIERGE_OIDC_CLIENT_SECRET", "super-secret")
	t.Setenv("CONCIERGE_OIDC_REDIRECT_URL", "https://concierge.example.com/api/v1/auth/callback")
	t.Setenv("CONCIERGE_OIDC_SCOPES", "email, profile email")
	t.Setenv("CONCIERGE_OIDC_PROVIDER_NAME", "Keycloak")
	t.Setenv("CONCIERGE_OIDC_END_SESSION", "true")
	t.Setenv("CONCIERGE_OIDC_POST_LOGOUT_REDIRECT_URL", "https://concierge.example.com/")
	t.Setenv("CONCIERGE_SESSION_SECRET", "0123456789abcdef")
	t.Setenv("CONCIERGE_SESSION_TTL", "24h")
	t.Setenv("CONCIERGE_SESSION_MAX_TTL", "168h")
	t.Setenv("CONCIERGE_SESSION_SLIDING", "false")

	cfg := Default()
	cfg.ApplyEnv()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}
	if cfg.OIDCIssuerURL != "https://kc.example.com/realms/demo" {
		t.Fatalf("OIDCIssuerURL = %q", cfg.OIDCIssuerURL)
	}
	wantScopes := []string{"openid", "email", "profile"}
	if !reflect.DeepEqual(cfg.OIDCScopes, wantScopes) {
		t.Fatalf("OIDCScopes = %v, want %v", cfg.OIDCScopes, wantScopes)
	}
	if cfg.OIDCProviderName != "Keycloak" {
		t.Fatalf("OIDCProviderName = %q", cfg.OIDCProviderName)
	}
	if !cfg.OIDCEndSessionEnabled {
		t.Fatalf("OIDCEndSessionEnabled = false, want true")
	}
	if cfg.OIDCPostLogoutRedirectURL != "https://concierge.example.com/" {
		t.Fatalf("OIDCPostLogoutRedirectURL = %q", cfg.OIDCPostLogoutRedirectURL)
	}
	if cfg.SessionTTL != 24*time.Hour || cfg.SessionMaxTTL != 168*time.Hour {
		t.Fatalf("TTL/MaxTTL = %v/%v", cfg.SessionTTL, cfg.SessionMaxTTL)
	}
	if cfg.SessionSliding {
		t.Fatalf("SessionSliding = true, want false")
	}
}

func TestApplyEnv_LegacyGoogleFallback(t *testing.T) {
	t.Setenv("CONCIERGE_DATABASE_URL", "postgres://u:p@localhost/db")
	t.Setenv("CONCIERGE_OIDC_ISSUER_URL", "")
	t.Setenv("CONCIERGE_OIDC_CLIENT_ID", "")
	t.Setenv("CONCIERGE_OIDC_CLIENT_SECRET", "")
	t.Setenv("CONCIERGE_OIDC_REDIRECT_URL", "")
	t.Setenv("CONCIERGE_OIDC_PROVIDER_NAME", "")
	t.Setenv("CONCIERGE_GOOGLE_CLIENT_ID", "g-client")
	t.Setenv("CONCIERGE_GOOGLE_CLIENT_SECRET", "g-secret")
	t.Setenv("CONCIERGE_OAUTH_REDIRECT_URL", "http://localhost:8080/api/v1/auth/google/callback")
	t.Setenv("CONCIERGE_SESSION_SECRET", "0123456789abcdef")

	cfg := Default()
	cfg.ApplyEnv()

	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}
	if cfg.OIDCIssuerURL != "https://accounts.google.com" {
		t.Fatalf("OIDCIssuerURL = %q", cfg.OIDCIssuerURL)
	}
	if cfg.OIDCClientID != "g-client" || cfg.OIDCClientSecret != "g-secret" {
		t.Fatalf("client creds = %q / %q", cfg.OIDCClientID, cfg.OIDCClientSecret)
	}
	if cfg.OIDCRedirectURL != "http://localhost:8080/api/v1/auth/google/callback" {
		t.Fatalf("OIDCRedirectURL = %q", cfg.OIDCRedirectURL)
	}
	if cfg.OIDCProviderName != "Google" {
		t.Fatalf("OIDCProviderName = %q", cfg.OIDCProviderName)
	}
}

func TestApplyEnv_SessionMaxTTLFallsBackToTTL(t *testing.T) {
	t.Setenv("CONCIERGE_DATABASE_URL", "postgres://u:p@localhost/db")
	t.Setenv("CONCIERGE_OIDC_ISSUER_URL", "https://idp.example.com")
	t.Setenv("CONCIERGE_OIDC_CLIENT_ID", "cid")
	t.Setenv("CONCIERGE_OIDC_CLIENT_SECRET", "csec")
	t.Setenv("CONCIERGE_SESSION_SECRET", "0123456789abcdef")
	t.Setenv("CONCIERGE_SESSION_TTL", "1000h")
	t.Setenv("CONCIERGE_SESSION_MAX_TTL", "")

	cfg := Default()
	cfg.ApplyEnv()

	if cfg.SessionMaxTTL != 1000*time.Hour {
		t.Fatalf("SessionMaxTTL = %v, want 1000h", cfg.SessionMaxTTL)
	}
	if err := cfg.Validate(); err != nil {
		t.Fatalf("Validate() unexpected error: %v", err)
	}
}

func TestValidate_RejectsMaxTTLLessThanTTL(t *testing.T) {
	cfg := Default()
	cfg.DatabaseURL = "postgres://u:p@localhost/db"
	cfg.OIDCIssuerURL = "https://idp.example.com"
	cfg.OIDCClientID = "cid"
	cfg.OIDCClientSecret = "csec"
	cfg.SessionSecret = "0123456789abcdef"
	cfg.SessionTTL = 48 * time.Hour
	cfg.SessionMaxTTL = 24 * time.Hour

	if err := cfg.Validate(); err == nil {
		t.Fatalf("expected validation error when SessionMaxTTL < SessionTTL")
	}
}
