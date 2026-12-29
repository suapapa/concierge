// Package store provides PostgreSQL persistence backed by sqlc-generated queries.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/suapapa/concierge/internal/store/sqlcdb"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store wraps a connection pool and sqlc-generated queries.
type Store struct {
	pool *pgxpool.Pool
	q    *sqlcdb.Queries
}

// Connect opens a pool and returns a Store. Caller must Close on shutdown.
func Connect(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("connect database: %w", err)
	}
	if err := pool.Ping(ctx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return &Store{
		pool: pool,
		q:    sqlcdb.New(pool),
	}, nil
}

// Close releases the pool.
func (s *Store) Close() {
	if s != nil && s.pool != nil {
		s.pool.Close()
	}
}

// Pool exposes the underlying pool for transactions (optional).
func (s *Store) Pool() *pgxpool.Pool {
	if s == nil {
		return nil
	}
	return s.pool
}

// Queries exposes the underlying sqlc-generated Querier for advanced callers.
func (s *Store) Queries() sqlcdb.Querier {
	if s == nil {
		return nil
	}
	return s.q
}

// Migrate applies pending embedded SQL migrations using pressly/goose/v3.
func (s *Store) Migrate(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("store: nil")
	}
	subFS, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		return fmt.Errorf("sub migrations: %w", err)
	}
	db := stdlib.OpenDBFromPool(s.pool)
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, subFS)
	if err != nil {
		return fmt.Errorf("init goose provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply migrations: %w", err)
	}
	return nil
}

// User is a persisted account row.
type User struct {
	ID                 int64  `json:"id"`
	OIDCIssuer         string `json:"oidcIssuer"`
	OIDCSubject        string `json:"oidcSubject"`
	Email              string `json:"email"`
	DisplayName        string `json:"displayName,omitempty"`
	PictureURL         string `json:"pictureUrl,omitempty"`
	Role               string `json:"role"` // "admin" or "guest"
	Disabled           bool   `json:"disabled"`
	MaxPoolBytes       int64  `json:"maxPoolBytes"`
	MaxSingleFileBytes int64  `json:"maxSingleFileBytes"`
	DailyMaxUploads    int    `json:"dailyMaxUploads"`
}

// CreateSessionParams holds inputs for creating a database-backed user session.
type CreateSessionParams struct {
	UserID    int64
	TTL       time.Duration
	MaxTTL    time.Duration
	UserAgent string
	IPAddress string
	IDToken   string
}

// SessionInfo is returned when resolving an active session cookie.
type SessionInfo struct {
	SessionID         int64
	UserID            int64
	Role              string
	ExpiresAt         time.Time
	AbsoluteExpiresAt time.Time
	LastUsedAt        time.Time
}

// SessionMeta is persisted metadata for an active session (token hash is never exposed).
type SessionMeta struct {
	ID                int64     `json:"id"`
	CreatedAt         time.Time `json:"createdAt"`
	LastUsedAt        time.Time `json:"lastUsedAt"`
	ExpiresAt         time.Time `json:"expiresAt"`
	AbsoluteExpiresAt time.Time `json:"absoluteExpiresAt"`
	UserAgent         string    `json:"userAgent,omitempty"`
	IPAddress         string    `json:"ipAddress,omitempty"`
	Current           bool      `json:"current"`
}

// Ping checks database connectivity.
func (s *Store) Ping(ctx context.Context) error {
	if s == nil || s.pool == nil {
		return fmt.Errorf("store: nil")
	}
	return s.pool.Ping(ctx)
}

// UpsertOIDCUser inserts or updates a user keyed by (oidc_issuer, oidc_subject) and returns the row.
func (s *Store) UpsertOIDCUser(ctx context.Context, issuer, sub, email, displayName, pictureURL string, adminEmails map[string]struct{}) (*User, error) {
	issuer = strings.TrimSpace(issuer)
	sub = strings.TrimSpace(sub)
	email = strings.TrimSpace(email)
	normalized := strings.ToLower(email)

	existing, err := s.q.GetUserByOIDC(ctx, sqlcdb.GetUserByOIDCParams{
		OidcIssuer:  issuer,
		OidcSubject: sub,
	})
	if err == nil {
		if err := s.q.UpdateUserProfileOnLogin(ctx, sqlcdb.UpdateUserProfileOnLoginParams{
			OidcIssuer:  issuer,
			OidcSubject: sub,
			Email:       email,
			DisplayName: ptrIfNonEmpty(displayName),
			PictureUrl:  ptrIfNonEmpty(pictureURL),
		}); err != nil {
			return nil, err
		}
		return s.UserByID(ctx, existing.ID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	role := "guest"
	if _, ok := adminEmails[normalized]; ok {
		role = "admin"
	}
	row, err := s.q.InsertOIDCUser(ctx, sqlcdb.InsertOIDCUserParams{
		OidcIssuer:  issuer,
		OidcSubject: sub,
		Email:       email,
		DisplayName: ptrIfNonEmpty(displayName),
		PictureUrl:  ptrIfNonEmpty(pictureURL),
		Role:        role,
	})
	if err != nil {
		return nil, err
	}
	u := User{
		ID:                 row.ID,
		OIDCIssuer:         row.OidcIssuer,
		OIDCSubject:        row.OidcSubject,
		Email:              row.Email,
		DisplayName:        row.DisplayName,
		PictureURL:         row.PictureUrl,
		Role:               row.Role,
		Disabled:           row.Disabled,
		MaxPoolBytes:       row.QuotaMaxPoolBytes,
		MaxSingleFileBytes: row.QuotaMaxSingleFileBytes,
		DailyMaxUploads:    int(row.QuotaDailyMaxUploads),
	}
	return &u, nil
}

func ptrIfNonEmpty(s string) *string {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return &s
}

// CreateSession inserts a session and returns the raw token bytes (caller puts in cookie).
func (s *Store) CreateSession(ctx context.Context, params CreateSessionParams) (rawToken []byte, err error) {
	rawToken = make([]byte, 32)
	if _, err := rand.Read(rawToken); err != nil {
		return nil, err
	}
	sum := sha256.Sum256(rawToken)
	now := time.Now().UTC()
	expires := now.Add(params.TTL)
	absExpires := now.Add(params.MaxTTL)
	if params.MaxTTL <= 0 || absExpires.Before(expires) {
		absExpires = expires
	}
	err = s.q.CreateSession(ctx, sqlcdb.CreateSessionParams{
		UserID:            params.UserID,
		TokenHash:         sum[:],
		ExpiresAt:         expires,
		AbsoluteExpiresAt: absExpires,
		LastUsedAt:        now,
		UserAgent:         ptrIfNonEmpty(params.UserAgent),
		IpAddress:         ptrIfNonEmpty(params.IPAddress),
		IDToken:           ptrIfNonEmpty(params.IDToken),
	})
	if err != nil {
		return nil, err
	}
	return rawToken, nil
}

// LookupSession returns active session info if the token is valid and the owning user is not disabled.
func (s *Store) LookupSession(ctx context.Context, rawToken []byte) (*SessionInfo, error) {
	if len(rawToken) == 0 {
		return nil, pgx.ErrNoRows
	}
	sum := sha256.Sum256(rawToken)
	row, err := s.q.LookupSession(ctx, sum[:])
	if err != nil {
		return nil, err
	}
	return &SessionInfo{
		SessionID:         row.SessionID,
		UserID:            row.UserID,
		Role:              row.Role,
		ExpiresAt:         row.ExpiresAt,
		AbsoluteExpiresAt: row.AbsoluteExpiresAt,
		LastUsedAt:        row.LastUsedAt,
	}, nil
}

// TouchSession updates last_used_at and slides expires_at up to absolute_expires_at.
func (s *Store) TouchSession(ctx context.Context, sessionID int64, newExpiresAt time.Time) error {
	return s.q.TouchSession(ctx, sqlcdb.TouchSessionParams{
		ID:           sessionID,
		NewExpiresAt: newExpiresAt,
	})
}

// DeleteSessionReturningIDToken removes a session by raw token and returns its stored id_token, if any.
func (s *Store) DeleteSessionReturningIDToken(ctx context.Context, rawToken []byte) (string, error) {
	if len(rawToken) == 0 {
		return "", nil
	}
	sum := sha256.Sum256(rawToken)
	idToken, err := s.q.DeleteSessionReturningIDToken(ctx, sum[:])
	if errors.Is(err, pgx.ErrNoRows) {
		return "", nil
	}
	return idToken, err
}

// DeleteSession removes a session by raw token.
func (s *Store) DeleteSession(ctx context.Context, rawToken []byte) error {
	_, err := s.DeleteSessionReturningIDToken(ctx, rawToken)
	return err
}

// DeleteExpiredSessions removes sessions past either sliding or absolute expiry.
func (s *Store) DeleteExpiredSessions(ctx context.Context) (int64, error) {
	return s.q.DeleteExpiredSessions(ctx)
}

// ListUserSessions returns active sessions belonging to userID ordered by most recent activity.
func (s *Store) ListUserSessions(ctx context.Context, userID, currentSessionID int64) ([]SessionMeta, error) {
	rows, err := s.q.ListUserSessions(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]SessionMeta, 0, len(rows))
	for _, r := range rows {
		out = append(out, SessionMeta{
			ID:                r.ID,
			CreatedAt:         r.CreatedAt,
			LastUsedAt:        r.LastUsedAt,
			ExpiresAt:         r.ExpiresAt,
			AbsoluteExpiresAt: r.AbsoluteExpiresAt,
			UserAgent:         r.UserAgent,
			IPAddress:         r.IpAddress,
			Current:           currentSessionID > 0 && r.ID == currentSessionID,
		})
	}
	return out, nil
}

// DeleteUserSessionByID removes a specific session owned by userID.
func (s *Store) DeleteUserSessionByID(ctx context.Context, userID, sessionID int64) error {
	affected, err := s.q.DeleteUserSessionByID(ctx, sqlcdb.DeleteUserSessionByIDParams{
		ID:     sessionID,
		UserID: userID,
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// DeleteOtherUserSessions removes all sessions for userID except exceptSessionID.
func (s *Store) DeleteOtherUserSessions(ctx context.Context, userID, exceptSessionID int64) (int64, error) {
	return s.q.DeleteOtherUserSessions(ctx, sqlcdb.DeleteOtherUserSessionsParams{
		UserID: userID,
		ID:     exceptSessionID,
	})
}

// DeleteAllUserSessions removes all sessions for userID.
func (s *Store) DeleteAllUserSessions(ctx context.Context, userID int64) (int64, error) {
	return s.q.DeleteAllUserSessions(ctx, userID)
}

// ListUsers returns all users (admin UI).
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.q.ListUsers(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]User, 0, len(rows))
	for _, r := range rows {
		out = append(out, User{
			ID:                 r.ID,
			OIDCIssuer:         r.OidcIssuer,
			OIDCSubject:        r.OidcSubject,
			Email:              r.Email,
			DisplayName:        r.DisplayName,
			PictureURL:         r.PictureUrl,
			Role:               r.Role,
			Disabled:           r.Disabled,
			MaxPoolBytes:       r.QuotaMaxPoolBytes,
			MaxSingleFileBytes: r.QuotaMaxSingleFileBytes,
			DailyMaxUploads:    int(r.QuotaDailyMaxUploads),
		})
	}
	return out, nil
}

// SetUserRole updates role by user id.
func (s *Store) SetUserRole(ctx context.Context, userID int64, role string) error {
	if role != "admin" && role != "guest" {
		return fmt.Errorf("invalid role")
	}
	affected, err := s.q.SetUserRole(ctx, sqlcdb.SetUserRoleParams{
		ID:   userID,
		Role: role,
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// SetUserDisabled enables or disables a user account. When disabling, all active sessions for that user are revoked.
func (s *Store) SetUserDisabled(ctx context.Context, userID int64, disabled bool) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.q.WithTx(tx)
	affected, err := qtx.SetUserDisabled(ctx, sqlcdb.SetUserDisabledParams{
		ID:       userID,
		Disabled: disabled,
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return pgx.ErrNoRows
	}
	if disabled {
		if _, err := qtx.DeleteAllUserSessions(ctx, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CountAdmins returns how many active (non-disabled) users have admin role.
func (s *Store) CountAdmins(ctx context.Context) (int64, error) {
	return s.q.CountActiveAdmins(ctx)
}

// UserByID loads a user by primary key.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	row, err := s.q.GetUserByID(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &User{
		ID:                 row.ID,
		OIDCIssuer:         row.OidcIssuer,
		OIDCSubject:        row.OidcSubject,
		Email:              row.Email,
		DisplayName:        row.DisplayName,
		PictureURL:         row.PictureUrl,
		Role:               row.Role,
		Disabled:           row.Disabled,
		MaxPoolBytes:       row.QuotaMaxPoolBytes,
		MaxSingleFileBytes: row.QuotaMaxSingleFileBytes,
		DailyMaxUploads:    int(row.QuotaDailyMaxUploads),
	}, nil
}
