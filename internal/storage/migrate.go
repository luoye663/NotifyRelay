package storage

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"

	assets "github.com/luoye663/NotifyRelay"
)

type MigrationStatus struct {
	Version int
	Name    string
	Applied bool
}

func Migrate(ctx context.Context, db *sql.DB) error {
	return migrateFS(ctx, db, embeddedMigrations())
}

func migrateFS(ctx context.Context, db *sql.DB, files fs.FS) (resultErr error) {
	items, err := migrationFiles(files)
	if err != nil {
		return err
	}
	applied, err := appliedVersions(ctx, db, false)
	if err != nil {
		return err
	}
	known := make(map[int]bool, len(items))
	for _, item := range items {
		known[item.version] = true
	}
	for version := range applied {
		if !known[version] {
			return fmt.Errorf("database contains unknown migration version %d", version)
		}
	}
	var pending []migrationFile
	for _, item := range items {
		if !applied[item.version] {
			pending = append(pending, item)
		}
	}
	if len(pending) == 0 {
		return nil
	}

	conn, err := db.Conn(ctx)
	if err != nil {
		return fmt.Errorf("acquire migration connection: %w", err)
	}
	defer func() {
		resultErr = errors.Join(resultErr, conn.Close())
	}()
	if err := setForeignKeys(ctx, conn, false); err != nil {
		return fmt.Errorf("disable foreign keys for migrations: %w", err)
	}
	defer func() {
		restoreCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if err := setForeignKeys(restoreCtx, conn, true); err != nil {
			resultErr = errors.Join(resultErr, fmt.Errorf("restore foreign keys after migrations: %w", err))
		}
	}()

	for _, item := range pending {
		script, err := fs.ReadFile(files, item.filename)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", item.filename, err)
		}
		err = withConnTx(ctx, conn, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
				return err
			}
			if err := checkForeignKeys(ctx, tx); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx,
				"INSERT INTO schema_migrations(version, name, applied_at_ms) VALUES (?, ?, ?)",
				item.version, item.name, time.Now().UnixMilli())
			return err
		})
		if err != nil {
			return fmt.Errorf("apply migration %s: %w", item.filename, err)
		}
	}
	return nil
}

func setForeignKeys(ctx context.Context, conn *sql.Conn, enabled bool) error {
	value := 0
	pragma := "PRAGMA foreign_keys = OFF"
	if enabled {
		value = 1
		pragma = "PRAGMA foreign_keys = ON"
	}
	if _, err := conn.ExecContext(ctx, pragma); err != nil {
		return err
	}
	var actual int
	if err := conn.QueryRowContext(ctx, "PRAGMA foreign_keys").Scan(&actual); err != nil {
		return err
	}
	if actual != value {
		return fmt.Errorf("foreign_keys is %d, want %d", actual, value)
	}
	return nil
}

func withConnTx(ctx context.Context, conn *sql.Conn, fn func(*sql.Tx) error) (err error) {
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if err = fn(tx); err != nil {
		return err
	}
	err = tx.Commit()
	return err
}

func checkForeignKeys(ctx context.Context, tx *sql.Tx) error {
	rows, err := tx.QueryContext(ctx, "PRAGMA foreign_key_check")
	if err != nil {
		return err
	}
	defer rows.Close()
	if !rows.Next() {
		return rows.Err()
	}
	var table, parent string
	var rowID sql.NullInt64
	var foreignKeyID int
	if err := rows.Scan(&table, &rowID, &parent, &foreignKeyID); err != nil {
		return err
	}
	row := "without rowid"
	if rowID.Valid {
		row = fmt.Sprintf("rowid %d", rowID.Int64)
	}
	return fmt.Errorf("foreign key violation in table %s (%s), parent %s, constraint %d", table, row, parent, foreignKeyID)
}

func Status(ctx context.Context, db *sql.DB) ([]MigrationStatus, error) {
	return (&Database{Read: db}).Status(ctx)
}

func (d *Database) files() fs.FS {
	files := embeddedMigrations()
	if d.Postgres() {
		files, _ = fs.Sub(files, "postgres")
	}
	return files
}

func (d *Database) Status(ctx context.Context) ([]MigrationStatus, error) {
	items, err := migrationFiles(d.files())
	if err != nil {
		return nil, err
	}
	applied, err := appliedVersions(ctx, d.Read, d.Postgres())
	if err != nil {
		return nil, err
	}
	status := make([]MigrationStatus, 0, len(items))
	for _, item := range items {
		status = append(status, MigrationStatus{Version: item.version, Name: item.name, Applied: applied[item.version]})
		delete(applied, item.version)
	}
	for version := range applied {
		return nil, fmt.Errorf("database contains unknown migration version %d", version)
	}
	return status, nil
}

func embeddedMigrations() fs.FS {
	files, err := fs.Sub(assets.Migrations, "migrations")
	if err != nil {
		panic(err)
	}
	return files
}

func (d *Database) MigrationsCurrent(ctx context.Context) error {
	status, err := d.Status(ctx)
	if err != nil {
		return err
	}
	for _, item := range status {
		if !item.Applied {
			return fmt.Errorf("migration %04d_%s is pending", item.Version, item.Name)
		}
	}
	return nil
}

type migrationFile struct {
	filename string
	version  int
	name     string
}

func migrationFiles(files fs.FS) ([]migrationFile, error) {
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		return nil, fmt.Errorf("list migrations: %w", err)
	}
	var result []migrationFile
	seen := make(map[int]bool)
	for _, entry := range entries {
		if entry.IsDir() || path.Ext(entry.Name()) != ".sql" {
			continue
		}
		parts := strings.SplitN(strings.TrimSuffix(entry.Name(), ".sql"), "_", 2)
		if len(parts) != 2 || len(parts[0]) != 4 {
			return nil, fmt.Errorf("invalid migration filename %q", entry.Name())
		}
		version, err := strconv.Atoi(parts[0])
		if err != nil || version < 1 || seen[version] {
			return nil, fmt.Errorf("invalid migration version in %q", entry.Name())
		}
		seen[version] = true
		result = append(result, migrationFile{entry.Name(), version, parts[1]})
	}
	sort.Slice(result, func(i, j int) bool { return result[i].version < result[j].version })
	return result, nil
}

type queryer interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
	QueryRowContext(context.Context, string, ...any) *sql.Row
}

func appliedVersions(ctx context.Context, db queryer, pg bool) (map[int]bool, error) {
	var exists bool
	query := "SELECT EXISTS (SELECT 1 FROM sqlite_master WHERE type = 'table' AND name = 'schema_migrations')"
	if pg {
		query = "SELECT to_regclass('notifyrelay.schema_migrations') IS NOT NULL"
	}
	if err := db.QueryRowContext(ctx, query).Scan(&exists); err != nil {
		return nil, fmt.Errorf("inspect migration table: %w", err)
	}
	result := make(map[int]bool)
	if !exists {
		return result, nil
	}
	rows, err := db.QueryContext(ctx, "SELECT version FROM schema_migrations")
	if err != nil {
		return nil, fmt.Errorf("read migration versions: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var version int
		if err := rows.Scan(&version); err != nil {
			return nil, err
		}
		result[version] = true
	}
	return result, rows.Err()
}
