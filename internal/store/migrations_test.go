package store

import (
	"database/sql"
	"io/fs"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
)

func TestEmbeddedMigrations_GooseProvider(t *testing.T) {
	subFS, err := fs.Sub(migrationFS, "migrations")
	if err != nil {
		t.Fatalf("fs.Sub: %v", err)
	}
	db, err := sql.Open("pgx", "postgres://unused:unused@127.0.0.1:5432/unused?sslmode=disable")
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	defer func() { _ = db.Close() }()

	provider, err := goose.NewProvider(goose.DialectPostgres, db, subFS)
	if err != nil {
		t.Fatalf("goose.NewProvider: %v", err)
	}

	sources := provider.ListSources()
	if len(sources) != 7 {
		t.Fatalf("len(sources) = %d, want 7", len(sources))
	}
	for i, src := range sources {
		wantVersion := int64(i + 1)
		if src.Version != wantVersion {
			t.Fatalf("sources[%d].Version = %d, want %d (%s)", i, src.Version, wantVersion, src.Path)
		}
		if src.Type != goose.TypeSQL {
			t.Fatalf("sources[%d].Type = %v, want sql", i, src.Type)
		}
	}
}
