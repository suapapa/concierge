package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/suapapa/concierge/internal/store/sqlcdb"
)

// ActiveRefDB stores per-key in-flight download counts in PostgreSQL for multi-instance consistency.
type ActiveRefDB struct {
	pool *pgxpool.Pool
	q    *sqlcdb.Queries
}

// ActiveRefDB returns a DB-backed active reference counter. Caller must not use after Store.Close.
func (s *Store) ActiveRefDB() *ActiveRefDB {
	if s == nil || s.pool == nil {
		return nil
	}
	return &ActiveRefDB{
		pool: s.pool,
		q:    s.q,
	}
}

// Read returns a copy of all keys with a positive reference count.
func (a *ActiveRefDB) Read(ctx context.Context) (map[string]int, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if a == nil || a.q == nil {
		return nil, fmt.Errorf("store: nil ActiveRefDB")
	}
	rows, err := a.q.ListActiveRefs(ctx)
	if err != nil {
		return nil, err
	}
	out := make(map[string]int, len(rows))
	for _, r := range rows {
		out[r.Key] = int(r.RefCount)
	}
	return out, nil
}

// Count returns the active reference count for key (0 if absent).
func (a *ActiveRefDB) Count(ctx context.Context, key string) (int, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	if a == nil || a.q == nil {
		return 0, fmt.Errorf("store: nil ActiveRefDB")
	}
	n, err := a.q.GetActiveRefCount(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// Increment adds one active reference for key (requires a luggage_objects row for key).
func (a *ActiveRefDB) Increment(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a == nil || a.q == nil {
		return fmt.Errorf("store: nil ActiveRefDB")
	}
	return a.q.IncrementActiveRef(ctx, key)
}

// Decrement removes one active reference for key (no-op if key is absent).
func (a *ActiveRefDB) Decrement(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a == nil || a.pool == nil || a.q == nil {
		return fmt.Errorf("store: nil ActiveRefDB")
	}
	tx, err := a.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback(ctx) }()

	qtx := a.q.WithTx(tx)
	n, err := qtx.DecrementActiveRef(ctx, key)
	if errors.Is(err, pgx.ErrNoRows) {
		return tx.Commit(ctx)
	}
	if err != nil {
		return err
	}
	if n <= 0 {
		if err := qtx.DeleteActiveRef(ctx, key); err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

// DeleteKey removes bookkeeping for key regardless of count.
func (a *ActiveRefDB) DeleteKey(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if a == nil || a.q == nil {
		return fmt.Errorf("store: nil ActiveRefDB")
	}
	return a.q.DeleteActiveRef(ctx, key)
}
