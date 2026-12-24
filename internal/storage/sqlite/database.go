// Package sqlite owns SQLite connections, migrations, and health checks.
package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"

	_ "github.com/luoye663/NotifyRelay/internal/sqlitedriver"
)

const Filename = "notifyrelay.db"

type Database struct {
	Read            *sql.DB
	Write           *sql.DB
	Path            string
	queueStatements sync.Map // SQL 模板到 *sql.Stmt，随写连接池关闭
	lastPolicy      atomic.Pointer[cachedPolicy]
	groupMu         sync.Mutex
	group           *cycleGroup
}

func Open(ctx context.Context, dataDir string) (*Database, error) {
	database, err := Connect(ctx, dataDir)
	if err != nil {
		return nil, err
	}
	if err := Migrate(ctx, database.Write); err != nil {
		_ = database.Close()
		return nil, err
	}
	if err := database.CheckReady(ctx); err != nil {
		_ = database.Close()
		return nil, fmt.Errorf("validate database: %w", err)
	}
	return database, nil
}

// Connect opens the pools without applying migrations. It is intended for
// migration inspection; application startup should use Open.
func Connect(ctx context.Context, dataDir string) (*Database, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(dataDir, Filename))
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	writeDB, err := sql.Open("sqlite", DSN(path, false))
	if err != nil {
		return nil, fmt.Errorf("open write database: %w", err)
	}
	writeDB.SetMaxOpenConns(1)
	writeDB.SetMaxIdleConns(1)
	writeDB.SetConnMaxLifetime(0)
	if err := writeDB.PingContext(ctx); err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("connect write database: %w", err)
	}
	readDB, err := sql.Open("sqlite", DSN(path, true))
	if err != nil {
		_ = writeDB.Close()
		return nil, fmt.Errorf("open read database: %w", err)
	}
	readDB.SetMaxOpenConns(4)
	readDB.SetMaxIdleConns(4)
	readDB.SetConnMaxLifetime(0)
	if err := readDB.PingContext(ctx); err != nil {
		_ = readDB.Close()
		_ = writeDB.Close()
		return nil, fmt.Errorf("connect read database: %w", err)
	}

	return &Database{Read: readDB, Write: writeDB, Path: path}, nil
}

func DSN(path string, readOnly bool) string {
	values := url.Values{
		"_journal_mode": {"WAL"},
		"_synchronous":  {"FULL"},
		"_busy_timeout": {"5000"},
		"_foreign_keys": {"1"},
		"_dqs":          {"0"},
		"_pragma": {
			"cache_size(-20000)",
			"temp_store(MEMORY)",
			"wal_autocheckpoint(1000)",
			"journal_size_limit(67108864)",
		},
	}
	if readOnly {
		values.Set("_query_only", "1")
	} else {
		values.Set("_txlock", "immediate")
	}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: values.Encode()}).String()
}

func VerifyDSN(path string) string {
	values := url.Values{"mode": {"ro"}, "_query_only": {"1"}, "_foreign_keys": {"1"}, "_dqs": {"0"}}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: values.Encode()}).String()
}

func (d *Database) Close() error {
	return errors.Join(d.Read.Close(), d.Write.Close())
}

func WithTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) (err error) {
	tx, err := db.BeginTx(ctx, nil)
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
