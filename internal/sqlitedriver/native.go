//go:build cgo && sqlite_fts5

// Package sqlitedriver selects the SQLite implementation at build time.
package sqlitedriver

import (
	"database/sql"

	sqlite3 "github.com/mattn/go-sqlite3"
)

const Backend = "cgo"

func Version() string {
	version, _, _ := sqlite3.Version()
	return version
}

func init() {
	// 原生驱动不解析 modernc 的 _pragma 参数。连接池扩容或重连时，
	// 每条连接都要重新设置缓存、临时表和 WAL 参数。
	sql.Register("sqlite", &sqlite3.SQLiteDriver{ConnectHook: func(c *sqlite3.SQLiteConn) error {
		_, err := c.Exec(`PRAGMA cache_size=-20000;
PRAGMA temp_store=MEMORY;
PRAGMA wal_autocheckpoint=1000;
PRAGMA journal_size_limit=67108864;`, nil)
		return err
	}})
}
