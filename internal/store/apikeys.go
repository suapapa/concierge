package store

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/suapapa/concierge/internal/store/sqlcdb"
)

const apiKeyPrefix = "concierge_"

// APIKeyMeta is persisted key metadata (secret is never stored or listed).
type APIKeyMeta struct {
	ID         int64      `json:"id"`
	Prefix     string     `json:"prefix"`
	Label      string     `json:"label,omitempty"`
	CreatedAt  time.Time  `json:"createdAt"`
	LastUsedAt *time.Time `json:"lastUsedAt,omitempty"`
}

// CreateAPIKey generates a new secret, stores its hash, and returns metadata plus the plaintext secret once.
func (s *Store) CreateAPIKey(ctx context.Context, userID int64, label string) (*APIKeyMeta, string, error) {
	if s == nil || s.q == nil {
		return nil, "", pgx.ErrNoRows
	}
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return nil, "", err
	}
	secret := apiKeyPrefix + base64.RawURLEncoding.EncodeToString(raw)
	prefix := secret
	if len(prefix) > 20 {
		prefix = prefix[:20]
	}
	sum := sha256.Sum256([]byte(secret))

	row, err := s.q.CreateAPIKey(ctx, sqlcdb.CreateAPIKeyParams{
		UserID:    userID,
		TokenHash: sum[:],
		Prefix:    prefix,
		Label:     ptrIfNonEmpty(label),
	})
	if err != nil {
		return nil, "", err
	}
	return &APIKeyMeta{
		ID:         row.ID,
		Prefix:     row.Prefix,
		Label:      row.Label,
		CreatedAt:  row.CreatedAt,
		LastUsedAt: row.LastUsedAt,
	}, secret, nil
}

// ListAPIKeys returns metadata for keys owned by the user.
func (s *Store) ListAPIKeys(ctx context.Context, userID int64) ([]APIKeyMeta, error) {
	if s == nil || s.q == nil {
		return nil, pgx.ErrNoRows
	}
	rows, err := s.q.ListAPIKeys(ctx, userID)
	if err != nil {
		return nil, err
	}
	out := make([]APIKeyMeta, 0, len(rows))
	for _, r := range rows {
		out = append(out, APIKeyMeta{
			ID:         r.ID,
			Prefix:     r.Prefix,
			Label:      r.Label,
			CreatedAt:  r.CreatedAt,
			LastUsedAt: r.LastUsedAt,
		})
	}
	return out, nil
}

// DeleteAPIKey removes a key row if it belongs to the user.
func (s *Store) DeleteAPIKey(ctx context.Context, userID, keyID int64) error {
	if s == nil || s.q == nil {
		return pgx.ErrNoRows
	}
	affected, err := s.q.DeleteAPIKey(ctx, sqlcdb.DeleteAPIKeyParams{
		ID:     keyID,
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

// LookupAPIKey validates a plaintext secret, updates last_used_at, and returns the owning user id and role.
func (s *Store) LookupAPIKey(ctx context.Context, rawSecret string) (userID int64, role string, err error) {
	if s == nil || s.q == nil {
		return 0, "", pgx.ErrNoRows
	}
	rawSecret = strings.TrimSpace(rawSecret)
	if rawSecret == "" || !strings.HasPrefix(rawSecret, apiKeyPrefix) {
		return 0, "", pgx.ErrNoRows
	}
	sum := sha256.Sum256([]byte(rawSecret))
	row, err := s.q.LookupAPIKey(ctx, sum[:])
	if err != nil {
		return 0, "", err
	}
	return row.UserID, row.Role, nil
}
