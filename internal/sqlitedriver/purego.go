//go:build !cgo || !sqlite_fts5

// Package sqlitedriver selects the SQLite implementation at build time.
package sqlitedriver

import (
	_ "modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

const Backend = "purego"

func Version() string { return sqlite3.SQLITE_VERSION }
