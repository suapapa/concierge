package auth

import (
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/suapapa/concierge/internal/config"
	"github.com/suapapa/concierge/internal/store"
	"golang.org/x/oauth2"
)

const (
	oidcTxCookieName = "concierge_oidc_tx"
	oidcTxMaxAgeSec  = 300
	maxUserAgentLen  = 512
)

// OAuthStore is the persistence surface required by the OIDC handler.
type OAuthStore interface {
	UpsertOIDCUser(ctx context.Context, issuer, sub, email, displayName, pictureURL string, adminEmails map[string]struct{}) (*store.User, error)
	CreateSession(ctx context.Context, params store.CreateSessionParams) ([]byte, error)
}

type oidcTx struct {
	State        string `json:"s"`
	Nonce        string `json:"n"`
	CodeVerifier string `json:"v"`
	IssuedAt     int64  `json:"t"`
}

// OAuth handles generic OIDC login redirects, callback verification, and optional RP-initiated logout.
type OAuth struct {
	cfg                *config.Config
	store              OAuthStore
	oauth2             *oauth2.Config
	ver                *oidc.IDTokenVerifier
	endSessionEndpoint string
}

// NewOAuth discovers the configured OIDC issuer and constructs the handler wiring.
func NewOAuth(ctx context.Context, cfg *config.Config, st OAuthStore) (*OAuth, error) {
	if cfg == nil || st == nil {
		return nil, fmt.Errorf("oauth: nil config or store")
	}
	provider, err := oidc.NewProvider(ctx, cfg.OIDCIssuerURL)
	if err != nil {
		return nil, fmt.Errorf("oidc provider: %w", err)
	}
	var disc struct {
		EndSessionEndpoint string `json:"end_session_endpoint"`
	}
	_ = provider.Claims(&disc)

	scopes := cfg.OIDCScopes
	if len(scopes) == 0 {
		scopes = config.DefaultOIDCScopes()
	}

	verifier := provider.Verifier(&oidc.Config{ClientID: cfg.OIDCClientID})
	o := &oauth2.Config{
		ClientID:     cfg.OIDCClientID,
		ClientSecret: cfg.OIDCClientSecret,
		RedirectURL:  cfg.OIDCRedirectURL,
		Scopes:       scopes,
		Endpoint:     provider.Endpoint(),
	}
	return &OAuth{
		cfg:                cfg,
		store:              st,
		oauth2:             o,
		ver:                verifier,
		endSessionEndpoint: strings.TrimSpace(disc.EndSessionEndpoint),
	}, nil
}

// Start creates a cookie-bound state/nonce/PKCE transaction and redirects the browser to the OIDC provider.
func (o *OAuth) Start(c *gin.Context) {
	state, err := randomHex(16)
	if err != nil {
		o.redirectAuthError(c, "server_error")
		return
	}
	nonce, err := randomHex(16)
	if err != nil {
		o.redirectAuthError(c, "server_error")
		return
	}
	tx := oidcTx{
		State:        state,
		Nonce:        nonce,
		CodeVerifier: oauth2.GenerateVerifier(),
		IssuedAt:     time.Now().UTC().Unix(),
	}
	signed, err := encodeOIDCTx(o.cfg.SessionSecret, tx)
	if err != nil {
		o.redirectAuthError(c, "server_error")
		return
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name:     oidcTxCookieName,
		Value:    signed,
		Path:     "/",
		MaxAge:   oidcTxMaxAgeSec,
		HttpOnly: true,
		Secure:   o.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
	authURL := o.oauth2.AuthCodeURL(
		tx.State,
		oidc.Nonce(tx.Nonce),
		oauth2.S256ChallengeOption(tx.CodeVerifier),
	)
	c.Redirect(http.StatusFound, authURL)
}

// Callback verifies the cookie-bound state/nonce/PKCE transaction, exchanges the code,
// verifies the ID token, creates a DB session, and redirects to PostLoginRedirect.
func (o *OAuth) Callback(c *gin.Context) {
	o.clearTxCookie(c.Writer)

	if errParam := strings.TrimSpace(c.Query("error")); errParam != "" {
		if errParam == "access_denied" {
			o.redirectAuthError(c, "access_denied")
			return
		}
		o.redirectAuthError(c, "provider_error")
		return
	}

	rawCookie, err := c.Cookie(oidcTxCookieName)
	if err != nil || rawCookie == "" {
		o.redirectAuthError(c, "invalid_state")
		return
	}
	tx, ok := decodeOIDCTx(o.cfg.SessionSecret, rawCookie, time.Now().UTC())
	if !ok {
		o.redirectAuthError(c, "invalid_state")
		return
	}

	state := c.Query("state")
	if state == "" || subtle.ConstantTimeCompare([]byte(state), []byte(tx.State)) != 1 {
		o.redirectAuthError(c, "invalid_state")
		return
	}

	code := c.Query("code")
	if code == "" {
		o.redirectAuthError(c, "missing_code")
		return
	}

	tok, err := o.oauth2.Exchange(c.Request.Context(), code, oauth2.VerifierOption(tx.CodeVerifier))
	if err != nil {
		o.redirectAuthError(c, "token_exchange_failed")
		return
	}
	rawID, ok := tok.Extra("id_token").(string)
	if !ok || rawID == "" {
		o.redirectAuthError(c, "invalid_id_token")
		return
	}
	idTok, err := o.ver.Verify(c.Request.Context(), rawID)
	if err != nil {
		o.redirectAuthError(c, "invalid_id_token")
		return
	}
	if subtle.ConstantTimeCompare([]byte(idTok.Nonce), []byte(tx.Nonce)) != 1 {
		o.redirectAuthError(c, "invalid_nonce")
		return
	}

	var claims struct {
		Sub               string `json:"sub"`
		Email             string `json:"email"`
		EmailVerified     *bool  `json:"email_verified"`
		Name              string `json:"name"`
		PreferredUsername string `json:"preferred_username"`
		Picture           string `json:"picture"`
	}
	if err := idTok.Claims(&claims); err != nil {
		o.redirectAuthError(c, "missing_claims")
		return
	}
	sub := strings.TrimSpace(claims.Sub)
	email := strings.TrimSpace(claims.Email)
	if sub == "" || email == "" {
		o.redirectAuthError(c, "missing_claims")
		return
	}
	displayName := strings.TrimSpace(claims.Name)
	if displayName == "" {
		displayName = strings.TrimSpace(claims.PreferredUsername)
	}

	issuer := strings.TrimSpace(idTok.Issuer)
	if issuer == "" {
		issuer = o.cfg.OIDCIssuerURL
	}

	var adminSet map[string]struct{}
	if claims.EmailVerified == nil || *claims.EmailVerified {
		adminSet = make(map[string]struct{}, len(o.cfg.BootstrapAdminEmails))
		for _, e := range o.cfg.BootstrapAdminEmails {
			adminSet[strings.ToLower(strings.TrimSpace(e))] = struct{}{}
		}
	}

	u, err := o.store.UpsertOIDCUser(c.Request.Context(), issuer, sub, email, displayName, strings.TrimSpace(claims.Picture), adminSet)
	if err != nil {
		o.redirectAuthError(c, "server_error")
		return
	}
	if u.Disabled {
		o.redirectAuthError(c, "account_disabled")
		return
	}

	ttl := o.cfg.SessionTTL
	if ttl <= 0 {
		ttl = 7 * 24 * time.Hour
	}
	maxTTL := o.cfg.SessionMaxTTL
	if maxTTL < ttl {
		maxTTL = ttl
	}
	storedIDToken := ""
	if o.cfg.OIDCEndSessionEnabled {
		storedIDToken = rawID
	}
	userAgent := c.Request.UserAgent()
	if len(userAgent) > maxUserAgentLen {
		userAgent = userAgent[:maxUserAgentLen]
	}

	rawSess, err := o.store.CreateSession(c.Request.Context(), store.CreateSessionParams{
		UserID:    u.ID,
		TTL:       ttl,
		MaxTTL:    maxTTL,
		UserAgent: userAgent,
		IPAddress: c.ClientIP(),
		IDToken:   storedIDToken,
	})
	if err != nil {
		o.redirectAuthError(c, "server_error")
		return
	}

	SetSessionCookie(c.Writer, hex.EncodeToString(rawSess), int(ttl.Seconds()), o.cfg.CookieSecure)
	c.Redirect(http.StatusFound, safeRedirect(o.cfg.PostLoginRedirect))
}

// BuildEndSessionURL returns the IdP RP-Initiated Logout URL when enabled and discovered, or "".
func (o *OAuth) BuildEndSessionURL(idToken string) string {
	if o == nil || !o.cfg.OIDCEndSessionEnabled || o.endSessionEndpoint == "" {
		return ""
	}
	u, err := url.Parse(o.endSessionEndpoint)
	if err != nil {
		return ""
	}
	q := u.Query()
	if o.cfg.OIDCClientID != "" {
		q.Set("client_id", o.cfg.OIDCClientID)
	}
	if idToken != "" {
		q.Set("id_token_hint", idToken)
	}
	postLogout := strings.TrimSpace(o.cfg.OIDCPostLogoutRedirectURL)
	if postLogout == "" {
		redir := safeRedirect(o.cfg.PostLoginRedirect)
		if strings.HasPrefix(redir, "http://") || strings.HasPrefix(redir, "https://") {
			postLogout = redir
		}
	}
	if postLogout != "" {
		q.Set("post_logout_redirect_uri", postLogout)
	}
	u.RawQuery = q.Encode()
	return u.String()
}

func (o *OAuth) clearTxCookie(w http.ResponseWriter) {
	http.SetCookie(w, &http.Cookie{
		Name:     oidcTxCookieName,
		Value:    "",
		Path:     "/",
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   o.cfg.CookieSecure,
		SameSite: http.SameSiteLaxMode,
	})
}

func (o *OAuth) redirectAuthError(c *gin.Context, code string) {
	c.Redirect(http.StatusFound, appendQueryParam(safeRedirect(o.cfg.PostLoginRedirect), "auth_error", code))
}

func safeRedirect(p string) string {
	p = strings.TrimSpace(p)
	if strings.HasPrefix(p, "/") && !strings.HasPrefix(p, "//") {
		return p
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		if u, err := url.Parse(p); err == nil && u.Host != "" {
			return u.String()
		}
	}
	return "/"
}

func appendQueryParam(rawURL, key, val string) string {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "/?" + url.Values{key: {val}}.Encode()
	}
	q := u.Query()
	q.Set(key, val)
	u.RawQuery = q.Encode()
	return u.String()
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func encodeOIDCTx(secret string, tx oidcTx) (string, error) {
	payloadBytes, err := json.Marshal(tx)
	if err != nil {
		return "", err
	}
	encoded := base64.RawURLEncoding.EncodeToString(payloadBytes)
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = m.Write([]byte(encoded))
	return encoded + "." + hex.EncodeToString(m.Sum(nil)), nil
}

func decodeOIDCTx(secret, raw string, now time.Time) (oidcTx, bool) {
	var tx oidcTx
	parts := strings.Split(raw, ".")
	if len(parts) != 2 {
		return tx, false
	}
	gotSig, err := hex.DecodeString(parts[1])
	if err != nil || len(gotSig) != sha256.Size {
		return tx, false
	}
	m := hmac.New(sha256.New, []byte(secret))
	_, _ = m.Write([]byte(parts[0]))
	if !hmac.Equal(m.Sum(nil), gotSig) {
		return tx, false
	}
	payloadBytes, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return tx, false
	}
	if err := json.Unmarshal(payloadBytes, &tx); err != nil {
		return tx, false
	}
	if tx.State == "" || tx.Nonce == "" || tx.CodeVerifier == "" || tx.IssuedAt <= 0 {
		return tx, false
	}
	nowUnix := now.UTC().Unix()
	if nowUnix-tx.IssuedAt > oidcTxMaxAgeSec || tx.IssuedAt > nowUnix+30 {
		return tx, false
	}
	return tx, true
}
