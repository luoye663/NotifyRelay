// Package storage 提供 SQLite 和 PostgreSQL 共用的事务及业务存储。
package storage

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

	"github.com/luoye663/NotifyRelay/internal/config"
	_ "github.com/luoye663/NotifyRelay/internal/sqlitedriver"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

const Filename = "notifyrelay.db"

type Database struct {
	queueQueries    queueQueries
	Read            *sql.DB
	Write           *sql.DB
	Path            string // SQLite 文件路径，PostgreSQL 使用 DataDir 保存密钥和备份。
	DataDir         string
	Options         config.Database
	writeStatements sync.Map // SQL 模板到 *sql.Stmt，随写连接池关闭
	lastPolicy      atomic.Pointer[cachedPolicy]
	cycleWriter     sync.Mutex // SQLite 写回期间，其他通道可以合并下一批
	groupMu         sync.Mutex
	group           *cycleGroup
}

func Open(ctx context.Context, dataDir string) (*Database, error) {
	return OpenWith(ctx, dataDir, config.Database{Driver: config.SQLite})
}

func OpenWith(ctx context.Context, dataDir string, options config.Database) (*Database, error) {
	return OpenTrial(ctx, dataDir, options, nil)
}

// OpenTrial 在主服务试运行前验证备份所属实例。普通启动传入 nil。
func OpenTrial(ctx context.Context, dataDir string, options config.Database, trial *postgres.Trial) (*Database, error) {
	if trial != nil && !trial.Matches(options) {
		return nil, errors.New("database target differs from upgrade journal")
	}
	database, err := ConnectWith(ctx, dataDir, options)
	if err != nil {
		return nil, err
	}
	if trial != nil {
		err = database.migratePostgres(ctx, database.files(), trial)
	} else {
		err = database.Migrate(ctx)
	}
	if err != nil {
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
	return ConnectWith(ctx, dataDir, config.Database{Driver: config.SQLite})
}

func ConnectWith(ctx context.Context, dataDir string, options config.Database) (*Database, error) {
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return nil, fmt.Errorf("create data directory: %w", err)
	}
	path, err := filepath.Abs(filepath.Join(dataDir, Filename))
	if err != nil {
		return nil, fmt.Errorf("resolve database path: %w", err)
	}

	if options.Driver == config.Postgres {
		pool, err := postgres.Connect(ctx, options, false)
		if err != nil {
			return nil, err
		}
		db := &Database{Read: pool, Write: pool, DataDir: filepath.Dir(path), Options: options}
		db.queueQueries = buildQueueQueries(db)
		return db, nil
	}
	if options.Driver != config.SQLite {
		return nil, errors.New("unknown database driver")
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

	db := &Database{Read: readDB, Write: writeDB, Path: path, DataDir: filepath.Dir(path), Options: options}
	db.queueQueries = buildQueueQueries(db)
	return db, nil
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

// BackupSourceDSN 只读打开 WAL 源库。VACUUM INTO 还要写入新文件，
// 不能启用同时禁止目标库写入的 query_only。
func BackupSourceDSN(path string) string {
	values := url.Values{"mode": {"ro"}, "_synchronous": {"FULL"}, "_busy_timeout": {"5000"}, "_foreign_keys": {"1"}, "_dqs": {"0"}}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: values.Encode()}).String()
}

func VerifyDSN(path string) string {
	values := url.Values{"mode": {"ro"}, "_query_only": {"1"}, "_foreign_keys": {"1"}, "_dqs": {"0"}}
	return (&url.URL{Scheme: "file", Path: path, RawQuery: values.Encode()}).String()
}

func (d *Database) Postgres() bool { return d.Options.Driver == config.Postgres }

func (d *Database) Close() error {
	if d.Read == d.Write {
		return d.Write.Close()
	}
	return errors.Join(d.Read.Close(), d.Write.Close())
}

func WithTx(ctx context.Context, db *sql.DB, fn func(*sql.Tx) error) (err error) {
	return withOptions(ctx, db, nil, fn)
}

// 列表及其汇总需要同一快照，PostgreSQL 默认的 READ COMMITTED 每条语句都可能看到不同版本。
func (d *Database) snapshot() *sql.TxOptions {
	if d.Postgres() {
		return &sql.TxOptions{ReadOnly: true, Isolation: sql.LevelRepeatableRead}
	}
	return nil
}

func withOptions(ctx context.Context, db *sql.DB, opts *sql.TxOptions, fn func(*sql.Tx) error) error {
	tx, err := db.BeginTx(ctx, opts)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err = fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

// 在进入事务之前预编译，避免持有唯一写连接时再次向池申请连接。
func (d *Database) prepareWrite(ctx context.Context, query string) (*sql.Stmt, error) {
	if entry, ok := d.writeStatements.Load(query); ok {
		return entry.(*sql.Stmt), nil
	}
	stmt, err := d.Write.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	actual, loaded := d.writeStatements.LoadOrStore(query, stmt)
	if loaded {
		stmt.Close()
	}
	return actual.(*sql.Stmt), nil
}
