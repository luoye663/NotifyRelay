package storage

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
)

type Checks struct {
	SQLiteVersion   string
	PostgresVersion string
	JournalMode     string
	ForeignKeys     int
	Synchronous     int
	Integrity       string
}

func (d *Database) Check(ctx context.Context, full bool) (Checks, error) {
	result := Checks{}
	if d.Postgres() {
		return d.postgresCheck(ctx, full)
	}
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
	var one int
	if err := d.Read.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil || one != 1 {
		return fmt.Errorf("select one: %w", err)
	}
	if !d.Postgres() {
		var journal string
		var foreignKeys int
		if err := d.Read.QueryRowContext(ctx, "PRAGMA journal_mode").Scan(&journal); err != nil || journal != "wal" {
			return fmt.Errorf("journal_mode is %q: %w", journal, err)
		}
		if err := d.Read.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&foreignKeys); err != nil || foreignKeys != 1 {
			return fmt.Errorf("foreign_keys is %d: %w", foreignKeys, err)
		}
	}
	tx, err := d.Write.BeginTx(ctx, &sql.TxOptions{})
	if err != nil {
		return fmt.Errorf("begin write transaction: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value_json,updated_at_ms) VALUES('__ready_probe__','{}',0) ON CONFLICT(key) DO UPDATE SET updated_at_ms=excluded.updated_at_ms`); err != nil {
		_ = tx.Rollback()
		return fmt.Errorf("write probe: %w", err)
	}
	if err := tx.Rollback(); err != nil {
		return fmt.Errorf("rollback write probe: %w", err)
	}
	directory := filepath.Dir(d.Path)
	if d.Postgres() {
		directory = d.DataDir
	}
	probe, err := os.CreateTemp(directory, ".notifyrelay-ready-*")
	if err != nil {
		return fmt.Errorf("data directory is not writable: %w", err)
	}
	name := probe.Name()
	closeErr := probe.Close()
	removeErr := os.Remove(name)
	if closeErr != nil || removeErr != nil {
		return fmt.Errorf("data directory write probe cleanup: %w", errorsJoin(closeErr, removeErr))
	}
	return nil
}

func errorsJoin(values ...error) error {
	for _, value := range values {
		if value != nil {
			return value
		}
	}
	return nil
}
