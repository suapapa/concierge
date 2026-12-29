package auth

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/suapapa/concierge/internal/config"
	"github.com/suapapa/concierge/internal/store"
)

type fakeOAuthStore struct {
	user           *store.User
	upsertErr      error
	createErr      error
	lastIssuer     string
	lastSub        string
	lastDisplay    string
	lastAdminSet   map[string]struct{}
	lastSessParams store.CreateSessionParams
	sessionCreated bool
}

func (f *fakeOAuthStore) UpsertOIDCUser(_ context.Context, issuer, sub, email, displayName, _ string, adminEmails map[string]struct{}) (*store.User, error) {
	f.lastIssuer = issuer
	f.lastSub = sub
	f.lastDisplay = displayName
	f.lastAdminSet = adminEmails
	if f.upsertErr != nil {
		return nil, f.upsertErr
	}
	if f.user != nil {
		return f.user, nil
	}
	role := RoleGuest
	if _, ok := adminEmails[strings.ToLower(email)]; ok {
		role = RoleAdmin
	}
	return &store.User{
		ID:          10,
		OIDCIssuer:  issuer,
		OIDCSubject: sub,
		Email:       email,
		DisplayName: displayName,
		Role:        role,
	}, nil
}

func (f *fakeOAuthStore) CreateSession(_ context.Context, params store.CreateSessionParams) ([]byte, error) {
	f.lastSessParams = params
	f.sessionCreated = true
	if f.createErr != nil {
		return nil, f.createErr
	}
	return []byte("0123456789abcdef0123456789abcdef"), nil
}

type mockOIDCProvider struct {
	server           *httptest.Server
	key              *rsa.PrivateKey
	kid              string
	lastCodeVerifier string
	nextClaims       map[string]any
}

func newMockOIDCProvider(t *testing.T) *mockOIDCProvider {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("rsa key: %v", err)
	}
	m := &mockOIDCProvider{key: key, kid: "test-key-1"}

	mux := http.NewServeMux()
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                m.server.URL,
			"authorization_endpoint":                m.server.URL + "/auth",
			"token_endpoint":                        m.server.URL + "/token",
			"jwks_uri":                              m.server.URL + "/jwks",
			"end_session_endpoint":                  m.server.URL + "/logout",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"keys": []map[string]any{
				{
					"kty": "RSA",
					"kid": m.kid,
					"use": "sig",
					"alg": "RS256",
					"n":   base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
					"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
				},
			},
		})
	})
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "bad form", http.StatusBadRequest)
			return
		}
		m.lastCodeVerifier = r.FormValue("code_verifier")
		idToken := m.signJWT(t, m.nextClaims)
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"access_token": "mock-access",
			"token_type":   "Bearer",
			"expires_in":   300,
			"id_token":     idToken,
		})
	})
	m.server = httptest.NewServer(mux)
	t.Cleanup(m.server.Close)
	return m
}

func (m *mockOIDCProvider) signJWT(t *testing.T, claims map[string]any) string {
	t.Helper()
	headerBytes, err := json.Marshal(map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": m.kid,
	})
	if err != nil {
		t.Fatalf("marshal header: %v", err)
	}
	claimsBytes, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal claims: %v", err)
	}
	signingInput := base64.RawURLEncoding.EncodeToString(headerBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(signingInput))
	sig, err := rsa.SignPKCS1v15(rand.Reader, m.key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(sig)
}

func TestOIDCTxCookieEncoding(t *testing.T) {
	now := time.Now().UTC()
	tx := oidcTx{State: "s1", Nonce: "n1", CodeVerifier: "v1", IssuedAt: now.Unix()}
	encoded, err := encodeOIDCTx("0123456789abcdef", tx)
	if err != nil {
		t.Fatalf("encodeOIDCTx: %v", err)
	}
	got, ok := decodeOIDCTx("0123456789abcdef", encoded, now)
	if !ok || got != tx {
		t.Fatalf("decodeOIDCTx = %+v, %v", got, ok)
	}
	if _, ok := decodeOIDCTx("wrong-secret-0123456", encoded, now); ok {
		t.Fatalf("expected invalid signature with wrong secret")
	}
	if _, ok := decodeOIDCTx("0123456789abcdef", encoded, now.Add(10*time.Minute)); ok {
		t.Fatalf("expected expired tx cookie to be rejected")
	}
	if _, ok := decodeOIDCTx("0123456789abcdef", "a"+encoded[1:], now); ok {
		t.Fatalf("expected tampered payload to be rejected")
	}
}

func TestSafeRedirectAndEndSession(t *testing.T) {
	cases := map[string]string{
		"/":                        "/",
		"/dashboard?tab=1":         "/dashboard?tab=1",
		"//evil.example.com":       "/",
		"http://localhost:5173/":   "http://localhost:5173/",
		"https://app.example.com/": "https://app.example.com/",
		"javascript:alert(1)":      "/",
	}
	for in, want := range cases {
		if got := safeRedirect(in); got != want {
			t.Fatalf("safeRedirect(%q) = %q, want %q", in, got, want)
		}
	}

	o := &OAuth{
		cfg: &config.Config{
			OIDCClientID:              "concierge",
			OIDCEndSessionEnabled:     true,
			OIDCPostLogoutRedirectURL: "https://app.example.com/logged-out",
		},
		endSessionEndpoint: "https://kc.example.com/realms/demo/protocol/openid-connect/logout",
	}
	got := o.BuildEndSessionURL("tok123")
	u, err := url.Parse(got)
	if err != nil {
		t.Fatalf("parse end session url: %v", err)
	}
	if u.Query().Get("client_id") != "concierge" || u.Query().Get("id_token_hint") != "tok123" ||
		u.Query().Get("post_logout_redirect_uri") != "https://app.example.com/logged-out" {
		t.Fatalf("unexpected end session query: %s", u.RawQuery)
	}
	o.cfg.OIDCEndSessionEnabled = false
	if o.BuildEndSessionURL("tok123") != "" {
		t.Fatalf("expected empty end session URL when disabled")
	}
}

func startOIDCLogin(t *testing.T, o *OAuth) (txCookie *http.Cookie, state, nonce, challenge string) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/api/v1/auth/login", nil)
	o.Start(c)
	if w.Code != http.StatusFound {
		t.Fatalf("Start status = %d, want 302", w.Code)
	}
	loc, err := url.Parse(w.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse Location: %v", err)
	}
	if loc.Query().Get("code_challenge_method") != "S256" {
		t.Fatalf("expected PKCE S256, got %q", loc.Query().Get("code_challenge_method"))
	}
	for _, ck := range w.Result().Cookies() {
		if ck.Name == oidcTxCookieName {
			txCookie = ck
		}
	}
	if txCookie == nil {
		t.Fatalf("missing %s cookie", oidcTxCookieName)
	}
	return txCookie, loc.Query().Get("state"), loc.Query().Get("nonce"), loc.Query().Get("code_challenge")
}

func TestOAuth_StartAndCallback(t *testing.T) {
	mock := newMockOIDCProvider(t)
	st := &fakeOAuthStore{}
	cfg := config.Default()
	cfg.OIDCIssuerURL = mock.server.URL
	cfg.OIDCClientID = "concierge-test"
	cfg.OIDCClientSecret = "secret"
	cfg.OIDCRedirectURL = "http://localhost:8080/api/v1/auth/callback"
	cfg.SessionSecret = "0123456789abcdef"
	cfg.BootstrapAdminEmails = []string{"admin@example.com"}
	cfg.OIDCEndSessionEnabled = true

	o, err := NewOAuth(context.Background(), &cfg, st)
	if err != nil {
		t.Fatalf("NewOAuth: %v", err)
	}

	t.Run("success with PKCE, nonce, preferred_username fallback, and bootstrap admin", func(t *testing.T) {
		*st = fakeOAuthStore{}
		txCookie, state, nonce, _ := startOIDCLogin(t, o)
		now := time.Now().UTC()
		mock.nextClaims = map[string]any{
			"iss":                mock.server.URL,
			"sub":                "kc-user-1",
			"aud":                cfg.OIDCClientID,
			"exp":                now.Add(5 * time.Minute).Unix(),
			"iat":                now.Unix(),
			"nonce":              nonce,
			"email":              "admin@example.com",
			"email_verified":     true,
			"preferred_username": "kcadmin",
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?state="+url.QueryEscape(state)+"&code=abc", nil)
		req.AddCookie(txCookie)
		req.Header.Set("User-Agent", "TestBrowser/1.0")
		c, w := newTestGinContext(req)

		o.Callback(c)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/" {
			t.Fatalf("Callback status=%d loc=%q", w.Code, w.Header().Get("Location"))
		}
		if mock.lastCodeVerifier == "" {
			t.Fatalf("expected PKCE code_verifier in token exchange")
		}
		if st.lastIssuer != mock.server.URL || st.lastSub != "kc-user-1" || st.lastDisplay != "kcadmin" {
			t.Fatalf("unexpected upsert args: issuer=%q sub=%q display=%q", st.lastIssuer, st.lastSub, st.lastDisplay)
		}
		if _, ok := st.lastAdminSet["admin@example.com"]; !ok {
			t.Fatalf("expected verified email to receive bootstrap adminSet")
		}
		if !st.sessionCreated || st.lastSessParams.IDToken == "" || st.lastSessParams.UserAgent != "TestBrowser/1.0" {
			t.Fatalf("unexpected session params: %+v", st.lastSessParams)
		}
	})

	t.Run("unverified email does not receive bootstrap admin", func(t *testing.T) {
		*st = fakeOAuthStore{}
		txCookie, state, nonce, _ := startOIDCLogin(t, o)
		now := time.Now().UTC()
		mock.nextClaims = map[string]any{
			"iss":            mock.server.URL,
			"sub":            "kc-user-2",
			"aud":            cfg.OIDCClientID,
			"exp":            now.Add(5 * time.Minute).Unix(),
			"iat":            now.Unix(),
			"nonce":          nonce,
			"email":          "admin@example.com",
			"email_verified": false,
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?state="+url.QueryEscape(state)+"&code=abc", nil)
		req.AddCookie(txCookie)
		c, w := newTestGinContext(req)

		o.Callback(c)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/" {
			t.Fatalf("Callback status=%d loc=%q", w.Code, w.Header().Get("Location"))
		}
		if len(st.lastAdminSet) != 0 {
			t.Fatalf("expected empty adminSet for unverified email, got %v", st.lastAdminSet)
		}
	})

	t.Run("nonce mismatch redirects with invalid_nonce", func(t *testing.T) {
		*st = fakeOAuthStore{}
		txCookie, state, _, _ := startOIDCLogin(t, o)
		now := time.Now().UTC()
		mock.nextClaims = map[string]any{
			"iss":   mock.server.URL,
			"sub":   "kc-user-3",
			"aud":   cfg.OIDCClientID,
			"exp":   now.Add(5 * time.Minute).Unix(),
			"iat":   now.Unix(),
			"nonce": "wrong-nonce",
			"email": "user@example.com",
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?state="+url.QueryEscape(state)+"&code=abc", nil)
		req.AddCookie(txCookie)
		c, w := newTestGinContext(req)

		o.Callback(c)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/?auth_error=invalid_nonce" {
			t.Fatalf("Callback status=%d loc=%q", w.Code, w.Header().Get("Location"))
		}
		if st.sessionCreated {
			t.Fatalf("did not expect session on nonce mismatch")
		}
	})

	t.Run("disabled user redirects with account_disabled", func(t *testing.T) {
		*st = fakeOAuthStore{user: &store.User{ID: 99, Disabled: true, Role: RoleGuest}}
		txCookie, state, nonce, _ := startOIDCLogin(t, o)
		now := time.Now().UTC()
		mock.nextClaims = map[string]any{
			"iss":   mock.server.URL,
			"sub":   "kc-user-4",
			"aud":   cfg.OIDCClientID,
			"exp":   now.Add(5 * time.Minute).Unix(),
			"iat":   now.Unix(),
			"nonce": nonce,
			"email": "disabled@example.com",
		}
		req := httptest.NewRequest(http.MethodGet, "/api/v1/auth/callback?state="+url.QueryEscape(state)+"&code=abc", nil)
		req.AddCookie(txCookie)
		c, w := newTestGinContext(req)

		o.Callback(c)
		if w.Code != http.StatusFound || w.Header().Get("Location") != "/?auth_error=account_disabled" {
			t.Fatalf("Callback status=%d loc=%q", w.Code, w.Header().Get("Location"))
		}
		if st.sessionCreated {
			t.Fatalf("did not expect session for disabled user")
		}
	})
}
