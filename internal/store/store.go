// Package store provides PostgreSQL persistence for users and sessions.
package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"embed"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

// Store wraps a connection pool and user/session operations.
type Store struct {
	pool *pgxpool.Pool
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
	return &Store{pool: pool}, nil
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

// Migrate applies embedded SQL migrations in lexical order.
func (s *Store) Migrate(ctx context.Context) error {
	entries, err := migrationFS.ReadDir("migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if !e.IsDir() {
			names = append(names, e.Name())
		}
	}
	sort.Strings(names)
	for _, name := range names {
		b, err := migrationFS.ReadFile("migrations/" + name)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", name, err)
		}
		if _, err := s.pool.Exec(ctx, string(b)); err != nil {
			return fmt.Errorf("exec migration %s: %w", name, err)
		}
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

	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, oidc_issuer, oidc_subject, email, COALESCE(display_name,''), COALESCE(picture_url,''), role, disabled,
			quota_max_pool_bytes, quota_max_single_file_bytes, quota_daily_max_uploads
		FROM users WHERE oidc_issuer = $1 AND oidc_subject = $2`, issuer, sub,
	).Scan(&u.ID, &u.OIDCIssuer, &u.OIDCSubject, &u.Email, &u.DisplayName, &u.PictureURL, &u.Role, &u.Disabled,
		&u.MaxPoolBytes, &u.MaxSingleFileBytes, &u.DailyMaxUploads)
	if err == nil {
		_, err = s.pool.Exec(ctx, `
			UPDATE users SET email = $3, display_name = $4, picture_url = $5,
				last_login_at = now(), updated_at = now()
			WHERE oidc_issuer = $1 AND oidc_subject = $2`,
			issuer, sub, email, nullIfEmpty(displayName), nullIfEmpty(pictureURL))
		if err != nil {
			return nil, err
		}
		return s.UserByID(ctx, u.ID)
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, err
	}

	role := "guest"
	if _, ok := adminEmails[normalized]; ok {
		role = "admin"
	}
	err = s.pool.QueryRow(ctx, `
		INSERT INTO users (oidc_issuer, oidc_subject, email, display_name, picture_url, role, last_login_at)
		VALUES ($1, $2, $3, $4, $5, $6, now())
		RETURNING id, oidc_issuer, oidc_subject, email, COALESCE(display_name,''), COALESCE(picture_url,''), role, disabled,
			quota_max_pool_bytes, quota_max_single_file_bytes, quota_daily_max_uploads`,
		issuer, sub, email, nullIfEmpty(displayName), nullIfEmpty(pictureURL), role,
	).Scan(&u.ID, &u.OIDCIssuer, &u.OIDCSubject, &u.Email, &u.DisplayName, &u.PictureURL, &u.Role, &u.Disabled,
		&u.MaxPoolBytes, &u.MaxSingleFileBytes, &u.DailyMaxUploads)
	if err != nil {
		return nil, err
	}
	return &u, nil
}

func nullIfEmpty(s string) any {
	if strings.TrimSpace(s) == "" {
		return nil
	}
	return s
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
	_, err = s.pool.Exec(ctx, `
		INSERT INTO sessions (user_id, token_hash, expires_at, absolute_expires_at, last_used_at, user_agent, ip_address, id_token)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
		params.UserID, sum[:], expires, absExpires, now,
		nullIfEmpty(params.UserAgent), nullIfEmpty(params.IPAddress), nullIfEmpty(params.IDToken))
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
	var info SessionInfo
	err := s.pool.QueryRow(ctx, `
		SELECT s.id, u.id, u.role, s.expires_at, s.absolute_expires_at, s.last_used_at
		FROM sessions s
		JOIN users u ON u.id = s.user_id
		WHERE s.token_hash = $1
		  AND s.expires_at > now()
		  AND s.absolute_expires_at > now()
		  AND u.disabled = FALSE`, sum[:],
	).Scan(&info.SessionID, &info.UserID, &info.Role, &info.ExpiresAt, &info.AbsoluteExpiresAt, &info.LastUsedAt)
	if err != nil {
		return nil, err
	}
	return &info, nil
}

// TouchSession updates last_used_at and slides expires_at up to absolute_expires_at.
func (s *Store) TouchSession(ctx context.Context, sessionID int64, newExpiresAt time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE sessions
		SET last_used_at = now(),
		    expires_at = LEAST($2, absolute_expires_at)
		WHERE id = $1`, sessionID, newExpiresAt)
	return err
}

// DeleteSessionReturningIDToken removes a session by raw token and returns its stored id_token, if any.
func (s *Store) DeleteSessionReturningIDToken(ctx context.Context, rawToken []byte) (string, error) {
	if len(rawToken) == 0 {
		return "", nil
	}
	sum := sha256.Sum256(rawToken)
	var idToken string
	err := s.pool.QueryRow(ctx, `
		DELETE FROM sessions WHERE token_hash = $1 RETURNING COALESCE(id_token, '')`, sum[:],
	).Scan(&idToken)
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
	tag, err := s.pool.Exec(ctx, `
		DELETE FROM sessions WHERE expires_at <= now() OR absolute_expires_at <= now()`)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ListUserSessions returns active sessions belonging to userID ordered by most recent activity.
func (s *Store) ListUserSessions(ctx context.Context, userID, currentSessionID int64) ([]SessionMeta, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, created_at, last_used_at, expires_at, absolute_expires_at,
		       COALESCE(user_agent, ''), COALESCE(ip_address, '')
		FROM sessions
		WHERE user_id = $1 AND expires_at > now() AND absolute_expires_at > now()
		ORDER BY last_used_at DESC, id DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionMeta{}
	for rows.Next() {
		var m SessionMeta
		if err := rows.Scan(&m.ID, &m.CreatedAt, &m.LastUsedAt, &m.ExpiresAt, &m.AbsoluteExpiresAt, &m.UserAgent, &m.IPAddress); err != nil {
			return nil, err
		}
		m.Current = currentSessionID > 0 && m.ID == currentSessionID
		out = append(out, m)
	}
	return out, rows.Err()
}

// DeleteUserSessionByID removes a specific session owned by userID.
func (s *Store) DeleteUserSessionByID(ctx context.Context, userID, sessionID int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE id = $1 AND user_id = $2`, sessionID, userID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

// DeleteOtherUserSessions removes all sessions for userID except exceptSessionID.
func (s *Store) DeleteOtherUserSessions(ctx context.Context, userID, exceptSessionID int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1 AND id <> $2`, userID, exceptSessionID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// DeleteAllUserSessions removes all sessions for userID.
func (s *Store) DeleteAllUserSessions(ctx context.Context, userID int64) (int64, error) {
	tag, err := s.pool.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// ListUsers returns all users (admin UI).
func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, oidc_issuer, oidc_subject, email, COALESCE(display_name,''), COALESCE(picture_url,''), role, disabled,
			quota_max_pool_bytes, quota_max_single_file_bytes, quota_daily_max_uploads
		FROM users ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []User
	for rows.Next() {
		var u User
		if err := rows.Scan(&u.ID, &u.OIDCIssuer, &u.OIDCSubject, &u.Email, &u.DisplayName, &u.PictureURL, &u.Role, &u.Disabled,
			&u.MaxPoolBytes, &u.MaxSingleFileBytes, &u.DailyMaxUploads); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// SetUserRole updates role by user id.
func (s *Store) SetUserRole(ctx context.Context, userID int64, role string) error {
	if role != "admin" && role != "guest" {
		return fmt.Errorf("invalid role")
	}
	tag, err := s.pool.Exec(ctx, `UPDATE users SET role = $2, updated_at = now() WHERE id = $1`, userID, role)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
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

	tag, err := tx.Exec(ctx, `UPDATE users SET disabled = $2, updated_at = now() WHERE id = $1`, userID, disabled)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return pgx.ErrNoRows
	}
	if disabled {
		if _, err := tx.Exec(ctx, `DELETE FROM sessions WHERE user_id = $1`, userID); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// CountAdmins returns how many active (non-disabled) users have admin role.
func (s *Store) CountAdmins(ctx context.Context) (int64, error) {
	var n int64
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM users WHERE role = 'admin' AND disabled = FALSE`).Scan(&n)
	return n, err
}

// UserByID loads a user by primary key.
func (s *Store) UserByID(ctx context.Context, id int64) (*User, error) {
	var u User
	err := s.pool.QueryRow(ctx, `
		SELECT id, oidc_issuer, oidc_subject, email, COALESCE(display_name,''), COALESCE(picture_url,''), role, disabled,
			quota_max_pool_bytes, quota_max_single_file_bytes, quota_daily_max_uploads
		FROM users WHERE id = $1`, id,
	).Scan(&u.ID, &u.OIDCIssuer, &u.OIDCSubject, &u.Email, &u.DisplayName, &u.PictureURL, &u.Role, &u.Disabled,
		&u.MaxPoolBytes, &u.MaxSingleFileBytes, &u.DailyMaxUploads)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &u, nil
}
