package sqlite

import (
	"context"
	"fmt"
)

type Checks struct {
	SQLiteVersion string
	JournalMode   string
	ForeignKeys   int
	Synchronous   int
	Integrity     string
}

func (d *Database) Check(ctx context.Context, full bool) (Checks, error) {
	result := Checks{}
	if err := d.Read.QueryRowContext(ctx, "SELECT sqlite_version()").Scan(&result.SQLiteVersion); err != nil {
		return result, fmt.Errorf("SQLite version: %w", err)
	}
	if err := d.Read.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&result.JournalMode); err != nil {
		return result, fmt.Errorf("journal_mode: %w", err)
	}
	if err := d.Read.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&result.ForeignKeys); err != nil {
		return result, fmt.Errorf("foreign_keys: %w", err)
	}
	if err := d.Read.QueryRowContext(ctx, "PRAGMA synchronous").Scan(&result.Synchronous); err != nil {
		return result, fmt.Errorf("synchronous: %w", err)
	}
	pragma := "PRAGMA quick_check"
	if full {
		pragma = "PRAGMA integrity_check"
	}
	if err := d.Read.QueryRowContext(ctx, pragma).Scan(&result.Integrity); err != nil {
		return result, fmt.Errorf("database check: %w", err)
	}
	if result.JournalMode != "wal" {
		return result, fmt.Errorf("journal_mode is %q, want wal", result.JournalMode)
	}
	if result.ForeignKeys != 1 {
		return result, fmt.Errorf("foreign_keys is %d, want 1", result.ForeignKeys)
	}
	if result.Synchronous != 2 {
		return result, fmt.Errorf("synchronous is %d, want FULL (2)", result.Synchronous)
	}
	if result.Integrity != "ok" {
		return result, fmt.Errorf("database check returned %q", result.Integrity)
	}
	return result, nil
}

func (d *Database) CheckReady(ctx context.Context) error {
	if err := d.MigrationsCurrent(ctx); err != nil {
		return err
	}
	_, err := d.Check(ctx, false)
	return err
}
