package store

import (
	"context"
	"database/sql"
	"embed"
	"fmt"
	"sort"
)

//go:embed migrations/001_init.sql
var migrationsFS embed.FS

// Migrate applies all embedded migrations in order. It is idempotent:
// 001_init.sql uses CREATE TABLE IF NOT EXISTS and records its version.
func Migrate(ctx context.Context, db *sql.DB) error {
	b, err := migrationsFS.ReadFile("migrations/001_init.sql")
	if err != nil {
		return fmt.Errorf("read migration: %w", err)
	}
	if _, err := db.ExecContext(ctx, string(b)); err != nil {
		return fmt.Errorf("apply migration 001: %w", err)
	}
	return nil
}

// sortedStrings is a tiny helper kept here because both stores need
// deterministic ordering in tests.
func sortedStrings(in []string) []string {
	out := append([]string(nil), in...)
	sort.Strings(out)
	return out
}
