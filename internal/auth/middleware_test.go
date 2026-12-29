package auth

import (
	"context"
	"encoding/hex"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/suapapa/concierge/internal/store"
)

type fakeSessionLookup struct {
	info       *store.SessionInfo
	lookupErr  error
	touchCalls int
	lastNewExp time.Time
}

func (f *fakeSessionLookup) LookupSession(_ context.Context, _ []byte) (*store.SessionInfo, error) {
	if f.lookupErr != nil {
		return nil, f.lookupErr
	}
	return f.info, nil
}

func (f *fakeSessionLookup) TouchSession(_ context.Context, _ int64, newExpiresAt time.Time) error {
	f.touchCalls++
	f.lastNewExp = newExpiresAt
	return nil
}

type fakeAPIKeyLookup struct {
	uid  int64
	role string
	err  error
}

func (f *fakeAPIKeyLookup) LookupAPIKey(_ context.Context, _ string) (int64, string, error) {
	return f.uid, f.role, f.err
}

func newTestGinContext(req *http.Request) (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = req
	return c, w
}

func TestAuthenticateRequest_Precedence(t *testing.T) {
	sessToken := hex.EncodeToString([]byte("session-raw-bytes"))

	t.Run("legacy bearer wins over api key and session", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stat", nil)
		req.Header.Set("Authorization", "Bearer legacy-secret")
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, _ := newTestGinContext(req)

		ok := AuthenticateRequest(c, "legacy-secret", &fakeSessionLookup{
			info: &store.SessionInfo{SessionID: 9, UserID: 2, Role: RoleGuest, LastUsedAt: time.Now()},
		}, &fakeAPIKeyLookup{uid: 3, role: RoleGuest}, SessionCookieOptions{})
		if !ok {
			t.Fatalf("expected authenticated")
		}
		if !IsLegacyBearer(c) || AuthMethod(c) != AuthMethodLegacy {
			t.Fatalf("got legacy=%v method=%q", IsLegacyBearer(c), AuthMethod(c))
		}
	})

	t.Run("api key wins over session", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stat", nil)
		req.Header.Set("Authorization", "Bearer concierge_abc")
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, _ := newTestGinContext(req)

		ok := AuthenticateRequest(c, "legacy-secret", &fakeSessionLookup{
			info: &store.SessionInfo{SessionID: 9, UserID: 2, Role: RoleGuest, LastUsedAt: time.Now()},
		}, &fakeAPIKeyLookup{uid: 7, role: RoleAdmin}, SessionCookieOptions{})
		if !ok {
			t.Fatalf("expected authenticated")
		}
		uid, _ := UserID(c)
		role, _ := Role(c)
		if uid != 7 || role != RoleAdmin || AuthMethod(c) != AuthMethodAPIKey {
			t.Fatalf("got uid=%d role=%q method=%q", uid, role, AuthMethod(c))
		}
	})

	t.Run("invalid api key falls back to session cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/stat", nil)
		req.Header.Set("Authorization", "Bearer concierge_bad")
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, _ := newTestGinContext(req)

		ok := AuthenticateRequest(c, "", &fakeSessionLookup{
			info: &store.SessionInfo{
				SessionID:         42,
				UserID:            11,
				Role:              RoleGuest,
				ExpiresAt:         time.Now().Add(time.Hour),
				AbsoluteExpiresAt: time.Now().Add(24 * time.Hour),
				LastUsedAt:        time.Now(),
			},
		}, &fakeAPIKeyLookup{err: errors.New("not found")}, SessionCookieOptions{})
		if !ok {
			t.Fatalf("expected authenticated via session")
		}
		sid, okSid := SessionID(c)
		if !okSid || sid != 42 || AuthMethod(c) != AuthMethodSession {
			t.Fatalf("got sid=%d okSid=%v method=%q", sid, okSid, AuthMethod(c))
		}
	})
}

func TestAuthenticateRequest_SlidingSession(t *testing.T) {
	sessToken := hex.EncodeToString([]byte("0123456789abcdef"))

	t.Run("throttled when recently touched", func(t *testing.T) {
		now := time.Now().UTC()
		fs := &fakeSessionLookup{
			info: &store.SessionInfo{
				SessionID:         1,
				UserID:            5,
				Role:              RoleGuest,
				ExpiresAt:         now.Add(24 * time.Hour),
				AbsoluteExpiresAt: now.Add(48 * time.Hour),
				LastUsedAt:        now.Add(-1 * time.Minute),
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, w := newTestGinContext(req)

		if !AuthenticateRequest(c, "", fs, nil, SessionCookieOptions{
			TTL:           24 * time.Hour,
			Sliding:       true,
			TouchInterval: 5 * time.Minute,
		}) {
			t.Fatalf("expected authenticated")
		}
		if fs.touchCalls != 0 {
			t.Fatalf("touchCalls = %d, want 0", fs.touchCalls)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Fatalf("did not expect Set-Cookie header when throttled")
		}
	})

	t.Run("extends expiry and clamps to absolute max", func(t *testing.T) {
		now := time.Now().UTC()
		absExp := now.Add(3 * time.Hour)
		fs := &fakeSessionLookup{
			info: &store.SessionInfo{
				SessionID:         2,
				UserID:            5,
				Role:              RoleGuest,
				ExpiresAt:         now.Add(1 * time.Hour),
				AbsoluteExpiresAt: absExp,
				LastUsedAt:        now.Add(-10 * time.Minute),
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, w := newTestGinContext(req)

		if !AuthenticateRequest(c, "", fs, nil, SessionCookieOptions{
			Secure:        true,
			TTL:           24 * time.Hour,
			Sliding:       true,
			TouchInterval: 5 * time.Minute,
		}) {
			t.Fatalf("expected authenticated")
		}
		if fs.touchCalls != 1 {
			t.Fatalf("touchCalls = %d, want 1", fs.touchCalls)
		}
		if !fs.lastNewExp.Equal(absExp) {
			t.Fatalf("lastNewExp = %v, want clamped %v", fs.lastNewExp, absExp)
		}
		cookies := w.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Name != SessionCookieName() || !cookies[0].Secure || !cookies[0].HttpOnly {
			t.Fatalf("unexpected cookies: %+v", cookies)
		}
		if cookies[0].MaxAge <= 0 || cookies[0].MaxAge > int(3*time.Hour/time.Second) {
			t.Fatalf("unexpected MaxAge: %d", cookies[0].MaxAge)
		}
	})

	t.Run("sliding disabled still touches lastUsedAt without extending cookie", func(t *testing.T) {
		now := time.Now().UTC()
		origExp := now.Add(1 * time.Hour)
		fs := &fakeSessionLookup{
			info: &store.SessionInfo{
				SessionID:         3,
				UserID:            5,
				Role:              RoleGuest,
				ExpiresAt:         origExp,
				AbsoluteExpiresAt: now.Add(48 * time.Hour),
				LastUsedAt:        now.Add(-10 * time.Minute),
			},
		}
		req := httptest.NewRequest(http.MethodGet, "/", nil)
		req.AddCookie(&http.Cookie{Name: SessionCookieName(), Value: sessToken})
		c, w := newTestGinContext(req)

		if !AuthenticateRequest(c, "", fs, nil, SessionCookieOptions{
			TTL:           24 * time.Hour,
			Sliding:       false,
			TouchInterval: 5 * time.Minute,
		}) {
			t.Fatalf("expected authenticated")
		}
		if fs.touchCalls != 1 {
			t.Fatalf("touchCalls = %d, want 1", fs.touchCalls)
		}
		if !fs.lastNewExp.Equal(origExp) {
			t.Fatalf("lastNewExp = %v, want unchanged %v", fs.lastNewExp, origExp)
		}
		if len(w.Result().Cookies()) != 0 {
			t.Fatalf("did not expect Set-Cookie header when sliding is disabled")
		}
	})
}
