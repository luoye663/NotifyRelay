package sqlite

import (
	"context"
	"database/sql"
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

func migrateFS(ctx context.Context, db *sql.DB, files fs.FS) error {
	items, err := migrationFiles(files)
	if err != nil {
		return err
	}
	applied, err := appliedVersions(ctx, db)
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
	for _, item := range items {
		if applied[item.version] {
			continue
		}
		script, err := fs.ReadFile(files, item.filename)
		if err != nil {
			return fmt.Errorf("read migration %s: %w", item.filename, err)
		}
		err = WithTx(ctx, db, func(tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, string(script)); err != nil {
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

func Status(ctx context.Context, db *sql.DB) ([]MigrationStatus, error) {
	items, err := migrationFiles(embeddedMigrations())
	if err != nil {
		return nil, err
	}
	applied, err := appliedVersions(ctx, db)
	if err != nil {
		return nil, err
	}
	status := make([]MigrationStatus, 0, len(items))
	for _, item := range items {
		status = append(status, MigrationStatus{Version: item.version, Name: item.name, Applied: applied[item.version]})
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
	items, err := migrationFiles(embeddedMigrations())
	if err != nil {
		return err
	}
	applied, err := appliedVersions(ctx, d.Read)
	if err != nil {
		return err
	}
	for _, item := range items {
		if !applied[item.version] {
			return fmt.Errorf("migration %04d_%s is pending", item.version, item.name)
		}
		delete(applied, item.version)
	}
	for version := range applied {
		return fmt.Errorf("database contains unknown migration version %d", version)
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

func appliedVersions(ctx context.Context, db *sql.DB) (map[int]bool, error) {
	var exists int
	if err := db.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type = ? AND name = ?", "table", "schema_migrations").Scan(&exists); err != nil {
		return nil, fmt.Errorf("inspect migration table: %w", err)
	}
	result := make(map[int]bool)
	if exists == 0 {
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
