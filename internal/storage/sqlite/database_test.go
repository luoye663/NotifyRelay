package sqlite

import (
	"context"
	"database/sql"
	"io/fs"
	"net/url"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"
)

func TestDSNSafelyEncodesPathAndOptions(t *testing.T) {
	filename := filepath.Join(t.TempDir(), "name?# with space.db")
	dsn := DSN(filename, true)
	parsed, err := url.Parse(dsn)
	if err != nil {
		t.Fatalf("parse DSN: %v", err)
	}
	if parsed.Path != filename {
		t.Fatalf("DSN path = %q, want %q", parsed.Path, filename)
	}
	if parsed.Query().Get("_query_only") != "1" || parsed.Query().Get("_txlock") != "" {
		t.Fatalf("read DSN options are unsafe or incorrect: %s", dsn)
	}
}

func TestOpenCreatesAndMigratesDatabaseIdempotently(t *testing.T) {
	ctx := context.Background()
	directory := t.TempDir()
	database, err := Open(ctx, directory)
	if err != nil {
		t.Fatalf("first Open() error = %v", err)
	}
	if database.Write.Stats().MaxOpenConnections != 1 || database.Read.Stats().MaxOpenConnections != 4 {
		t.Fatalf("pool limits: write=%d read=%d", database.Write.Stats().MaxOpenConnections, database.Read.Stats().MaxOpenConnections)
	}
	if err := database.Close(); err != nil {
		t.Fatalf("first Close() error = %v", err)
	}

	database, err = Open(ctx, directory)
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	defer database.Close()
	var count int
	if err := database.Read.QueryRowContext(ctx, "SELECT count(*) FROM schema_migrations").Scan(&count); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if count != 2 {
		t.Fatalf("migration count = %d, want 2", count)
	}
	checks, err := database.Check(ctx, false)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if checks.JournalMode != "wal" || checks.Synchronous != 2 || checks.ForeignKeys != 1 || checks.Integrity != "ok" {
		t.Fatalf("unexpected checks: %+v", checks)
	}
}

func TestCheckReadyFailsWhenWritePoolOrDataDirectoryUnavailable(t *testing.T) {
	database := openTestDatabase(t)
	original := database.Path
	database.Path = filepath.Join(t.TempDir(), "missing", Filename)
	if err := database.CheckReady(context.Background()); err == nil || !strings.Contains(err.Error(), "data directory") {
		t.Fatalf("missing directory error=%v", err)
	}
	database.Path = original
	if err := database.Write.Close(); err != nil {
		t.Fatal(err)
	}
	if err := database.CheckReady(context.Background()); err == nil {
		t.Fatal("closed write pool remained ready")
	}
}

func TestCheckReadyRejectsReadOnlyWritePool(t *testing.T) {
	database := openTestDatabase(t)
	readOnly, err := sql.Open("sqlite", VerifyDSN(database.Path))
	if err != nil {
		t.Fatal(err)
	}
	defer readOnly.Close()
	probe := &Database{Read: database.Read, Write: readOnly, Path: database.Path}
	if err := probe.CheckReady(context.Background()); err == nil || !strings.Contains(err.Error(), "write probe") {
		t.Fatalf("read-only readiness error=%v", err)
	}
}

func TestForeignKeyConstraint(t *testing.T) {
	database := openTestDatabase(t)
	_, err := database.Write.ExecContext(context.Background(), `
		INSERT INTO admin_sessions
		(id, token_hash, user_id, csrf_token_hash, created_at_ms, last_seen_at_ms, expires_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?)`, "session", []byte("token"), "missing", []byte("csrf"), 1, 1, 2)
	if err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("foreign key insert error = %v", err)
	}
}

func TestMigrationFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	database, err := Connect(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer database.Close()
	files := fstest.MapFS{
		"0001_base.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at_ms INTEGER NOT NULL) STRICT;`)},
		"0002_bad.sql":  &fstest.MapFile{Data: []byte(`CREATE TABLE rollback_marker (id INTEGER); INSERT INTO missing_table VALUES (1);`)},
	}
	if err := migrateFS(ctx, database.Write, fs.FS(files)); err == nil {
		t.Fatal("migrateFS() succeeded, want failure")
	}
	var markerCount, versionCount int
	if err := database.Write.QueryRowContext(ctx,
		"SELECT count(*) FROM sqlite_master WHERE type = ? AND name = ?", "table", "rollback_marker").Scan(&markerCount); err != nil {
		t.Fatalf("inspect rollback marker: %v", err)
	}
	if err := database.Write.QueryRowContext(ctx,
		"SELECT count(*) FROM schema_migrations WHERE version = ?", 2).Scan(&versionCount); err != nil {
		t.Fatalf("inspect failed version: %v", err)
	}
	if markerCount != 0 || versionCount != 0 {
		t.Fatalf("failed migration was not rolled back: marker=%d version=%d", markerCount, versionCount)
	}
}

func TestFTSTriggersSynchronizeInsertUpdateDelete(t *testing.T) {
	ctx := context.Background()
	database := openTestDatabase(t)
	_, err := database.Write.ExecContext(ctx, `INSERT INTO messages
		(id, request_id, title, content, source, scheduled_at_ms, created_at_ms, updated_at_ms)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?)`, "message-1", "request-1", "alpha", "first body", "source-a", 1, 1, 1)
	if err != nil {
		t.Fatalf("insert message: %v", err)
	}
	assertFTSCount(t, database.Read, "alpha", 1)
	if _, err := database.Write.ExecContext(ctx, "UPDATE messages SET title = ?, content = ?, updated_at_ms = ? WHERE id = ?", "beta", "second body", 2, "message-1"); err != nil {
		t.Fatalf("update message: %v", err)
	}
	assertFTSCount(t, database.Read, "alpha", 0)
	assertFTSCount(t, database.Read, "beta", 1)
	if _, err := database.Write.ExecContext(ctx, "DELETE FROM messages WHERE id = ?", "message-1"); err != nil {
		t.Fatalf("delete message: %v", err)
	}
	assertFTSCount(t, database.Read, "beta", 0)
}

func TestConcurrentReadsDoNotBlockShortWrite(t *testing.T) {
	ctx := context.Background()
	database := openTestDatabase(t)
	const readers = 4
	releases := make([]chan struct{}, readers)
	started := make(chan struct{}, readers)
	for i := range readers {
		releases[i] = make(chan struct{})
		go func(release <-chan struct{}) {
			rows, err := database.Read.QueryContext(ctx, "SELECT name FROM sqlite_master")
			if err != nil {
				started <- struct{}{}
				return
			}
			defer rows.Close()
			rows.Next()
			started <- struct{}{}
			<-release
		}(releases[i])
	}
	for range readers {
		<-started
	}
	writeDone := make(chan error, 1)
	go func() {
		_, err := database.Write.ExecContext(ctx,
			"INSERT INTO app_settings(key, value_json, updated_at_ms) VALUES (?, ?, ?)", "test", `{}`, 1)
		writeDone <- err
	}()
	select {
	case err := <-writeDone:
		if err != nil {
			t.Fatalf("short write failed: %v", err)
		}
	case <-time.After(time.Second):
		t.Fatal("short write blocked by concurrent readers")
	}
	for _, release := range releases {
		close(release)
	}
}

func TestReadPoolIsQueryOnly(t *testing.T) {
	database := openTestDatabase(t)
	if _, err := database.Read.Exec("INSERT INTO app_settings(key, value_json, updated_at_ms) VALUES (?, ?, ?)", "blocked", `{}`, 1); err == nil {
		t.Fatal("write through read pool succeeded")
	}
}

func openTestDatabase(t *testing.T) *Database {
	t.Helper()
	database, err := Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return database
}

func assertFTSCount(t *testing.T, db *sql.DB, query string, want int) {
	t.Helper()
	var count int
	if err := db.QueryRow("SELECT count(*) FROM messages_fts WHERE messages_fts MATCH ?", query).Scan(&count); err != nil {
		t.Fatalf("FTS query %q: %v", query, err)
	}
	if count != want {
		t.Fatalf("FTS query %q count = %d, want %d", query, count, want)
	}
}
