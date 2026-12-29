package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/suapapa/concierge/internal/store/sqlcdb"
)

// Default quota values (must match migration defaults).
const (
	DefaultMaxPoolBytes       int64 = 100 * 1024 * 1024 // 100 MiB
	DefaultMaxSingleFileBytes int64 = 10 * 1024 * 1024  // 10 MiB
	DefaultDailyMaxUploads    int   = 10
)

// ErrDailyUploadQuotaExceeded is returned when the user has reached quota_daily_max_uploads for UTC today.
var ErrDailyUploadQuotaExceeded = errors.New("store: daily upload quota exceeded")

// ReserveDailyUpload increments today's upload counter after verifying the user is under the daily cap.
// Call ReleaseDailyUpload if the subsequent upload fails after this succeeds.
func (s *Store) ReserveDailyUpload(ctx context.Context, userID int64) error {
	if s == nil || s.pool == nil || s.q == nil {
		return fmt.Errorf("store: nil")
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := s.q.WithTx(tx)
	maxDaily, err := qtx.LockUserDailyQuota(ctx, userID)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return pgx.ErrNoRows
		}
		return err
	}

	count, err := qtx.LockUserDailyUploadCount(ctx, userID)
	if errors.Is(err, pgx.ErrNoRows) {
		count = 0
	} else if err != nil {
		return err
	}

	if count >= maxDaily {
		return ErrDailyUploadQuotaExceeded
	}

	if err := qtx.IncrementUserDailyUpload(ctx, userID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// ReleaseDailyUpload decrements today's counter after a failed upload (best-effort).
func (s *Store) ReleaseDailyUpload(ctx context.Context, userID int64) error {
	if s == nil || s.q == nil {
		return nil
	}
	return s.q.DecrementUserDailyUpload(ctx, userID)
}

// UpdateUserQuotas sets all three quota columns for a user (full replace).
func (s *Store) UpdateUserQuotas(ctx context.Context, userID int64, maxPool, maxSingle int64, daily int) error {
	if s == nil || s.q == nil {
		return fmt.Errorf("store: nil")
	}
	if err := validateQuotaTriple(maxPool, maxSingle, daily); err != nil {
		return err
	}
	affected, err := s.q.UpdateUserQuotas(ctx, sqlcdb.UpdateUserQuotasParams{
		ID:                      userID,
		QuotaMaxPoolBytes:       maxPool,
		QuotaMaxSingleFileBytes: maxSingle,
		QuotaDailyMaxUploads:    int32(daily), //nolint:gosec // bounded by validateQuotaTriple (<= 1_000_000)
	})
	if err != nil {
		return err
	}
	if affected == 0 {
		return pgx.ErrNoRows
	}
	return nil
}

func validateQuotaTriple(maxPool, maxSingle int64, daily int) error {
	if maxPool < 1 || maxSingle < 1 || daily < 1 {
		return fmt.Errorf("quotas must be positive integers")
	}
	if maxSingle > maxPool {
		return fmt.Errorf("max single file cannot exceed pool size")
	}
	const sanityCap int64 = 1 << 40 // 1 TiB
	if maxPool > sanityCap || maxSingle > sanityCap {
		return fmt.Errorf("quota exceeds server sanity cap")
	}
	if daily > 1_000_000 {
		return fmt.Errorf("daily upload cap too large")
	}
	return nil
}
