package store

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/suapapa/concierge/internal/store/sqlcdb"
)

// LuggageObject is one row in luggage_objects (metadata only; bytes live on disk).
type LuggageObject struct {
	Key           string
	OwnerUserID   int64
	Filename      string
	MimeType      string
	FileSizeBytes int64
	ExpiresAt     time.Time
	CreatedAt     time.Time
}

// InsertLuggage inserts a new luggage metadata row. Duplicate key returns an error from PostgreSQL.
func (s *Store) InsertLuggage(ctx context.Context, key string, ownerUserID int64, filename, mimeType string, fileSizeBytes int64, expiresAt time.Time) error {
	if s == nil || s.q == nil {
		return fmt.Errorf("store: nil")
	}
	return s.q.InsertLuggage(ctx, sqlcdb.InsertLuggageParams{
		Key:           key,
		OwnerUserID:   ownerUserID,
		Filename:      filename,
		MimeType:      mimeType,
		FileSizeBytes: fileSizeBytes,
		ExpiresAt:     expiresAt,
	})
}

// UpsertLuggage inserts or replaces a row (used by yaml→DB backfill).
func (s *Store) UpsertLuggage(ctx context.Context, key string, ownerUserID int64, filename, mimeType string, fileSizeBytes int64, expiresAt time.Time) error {
	if s == nil || s.q == nil {
		return fmt.Errorf("store: nil")
	}
	return s.q.UpsertLuggage(ctx, sqlcdb.UpsertLuggageParams{
		Key:           key,
		OwnerUserID:   ownerUserID,
		Filename:      filename,
		MimeType:      mimeType,
		FileSizeBytes: fileSizeBytes,
		ExpiresAt:     expiresAt,
	})
}

// DeleteLuggageByKey removes the metadata row for a key.
func (s *Store) DeleteLuggageByKey(ctx context.Context, key string) error {
	if s == nil || s.q == nil {
		return fmt.Errorf("store: nil")
	}
	return s.q.DeleteLuggageByKey(ctx, key)
}

// GetLuggageByKey loads metadata for a key. Returns (nil, nil) when not found.
func (s *Store) GetLuggageByKey(ctx context.Context, key string) (*LuggageObject, error) {
	if s == nil || s.q == nil {
		return nil, fmt.Errorf("store: nil")
	}
	row, err := s.q.GetLuggageByKey(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &LuggageObject{
		Key:           row.Key,
		OwnerUserID:   row.OwnerUserID,
		Filename:      row.Filename,
		MimeType:      row.MimeType,
		FileSizeBytes: row.FileSizeBytes,
		ExpiresAt:     row.ExpiresAt,
		CreatedAt:     row.CreatedAt,
	}, nil
}

// SumLuggageBytesByOwner returns the sum of file_size_bytes for objects owned by the user.
func (s *Store) SumLuggageBytesByOwner(ctx context.Context, ownerUserID int64) (int64, error) {
	if s == nil || s.q == nil {
		return 0, fmt.Errorf("store: nil")
	}
	return s.q.SumLuggageBytesByOwner(ctx, ownerUserID)
}

// ListLuggageKeysExpiredBefore returns keys with expires_at strictly before before, oldest first, at most limit rows.
func (s *Store) ListLuggageKeysExpiredBefore(ctx context.Context, before time.Time, limit int) ([]string, error) {
	if s == nil || s.q == nil {
		return nil, fmt.Errorf("store: nil")
	}
	if limit <= 0 {
		return nil, fmt.Errorf("store: limit must be positive")
	}
	if limit > math.MaxInt32 {
		limit = math.MaxInt32
	}
	return s.q.ListLuggageKeysExpiredBefore(ctx, sqlcdb.ListLuggageKeysExpiredBeforeParams{
		ExpiresAt: before.UTC(),
		Limit:     int32(limit),
	})
}

// ListLuggage returns all objects, optionally filtered by owner_user_id.
func (s *Store) ListLuggage(ctx context.Context, filterOwnerID *int64) ([]LuggageObject, error) {
	if s == nil || s.q == nil {
		return nil, fmt.Errorf("store: nil")
	}
	var rows []sqlcdb.LuggageObject
	var err error
	if filterOwnerID != nil {
		rows, err = s.q.ListLuggageByOwner(ctx, *filterOwnerID)
	} else {
		rows, err = s.q.ListLuggage(ctx)
	}
	if err != nil {
		return nil, err
	}
	out := make([]LuggageObject, 0, len(rows))
	for _, r := range rows {
		out = append(out, LuggageObject{
			Key:           r.Key,
			OwnerUserID:   r.OwnerUserID,
			Filename:      r.Filename,
			MimeType:      r.MimeType,
			FileSizeBytes: r.FileSizeBytes,
			ExpiresAt:     r.ExpiresAt,
			CreatedAt:     r.CreatedAt,
		})
	}
	return out, nil
}
