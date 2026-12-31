package storage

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

	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
	"github.com/luoye663/NotifyRelay/internal/testdb"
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
	if count != 28 {
		t.Fatalf("migration count = %d, want 28", count)
	}
	checks, err := database.Check(ctx, false)
	if err != nil {
		t.Fatalf("Check() error = %v", err)
	}
	if checks.JournalMode != "wal" || checks.Synchronous != 2 || checks.ForeignKeys != 1 || checks.Integrity != "ok" {
		t.Fatalf("unexpected checks: %+v", checks)
	}
}

func TestShortIDMigrationPreservesExistingChannelAndToken(t *testing.T) {
	db := openSQLiteDatabase(t)
	if _, err := db.Write.Exec(`
        DROP TABLE channel_short_ids;
        DELETE FROM schema_migrations WHERE version=14;
        INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('legacy','旧通道','fake',1,1,1,1);
        INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,allowed_channel_ids_json,rate_per_second,burst,created_at_ms,updated_at_ms)
        VALUES('token','direct','prefix',zeroblob(32),'["messages:send","messages:send:direct"]','["legacy"]',1,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(t.Context(), db.Write); err != nil {
		t.Fatal(err)
	}
	channel, err := (ChannelStore{DB: db}).Get(t.Context(), "legacy")
	if err != nil || channel.ShortID != "" || channel.Name != "旧通道" {
		t.Fatalf("channel=%+v err=%v", channel, err)
	}
	tokens, err := (AuthStore{DB: db}).LoadEnabledAPITokens(t.Context())
	if err != nil || len(tokens) != 1 || len(tokens[0].AllowedChannelIDs) != 1 || tokens[0].AllowedChannelIDs[0] != channel.ID {
		t.Fatalf("tokens=%v err=%v", tokens, err)
	}
}

func TestPendingCounterMigrationInitializesExistingDatabase(t *testing.T) {
	database := openSQLiteDatabase(t)
	ctx := context.Background()
	for _, statement := range []string{
		`DROP TRIGGER deliveries_pending_counter_insert`,
		`DROP TRIGGER deliveries_pending_counter_update`,
		`DROP TRIGGER deliveries_pending_counter_delete`,
		`DROP INDEX idx_deliveries_test_due`,
		`DROP INDEX idx_messages_expires`,
		`DROP TABLE delivery_queue_counters`,
		`DELETE FROM schema_migrations WHERE version IN (3,24)`,
		`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('channel','channel','fake',1,1,1,1)`,
		`INSERT INTO messages(id,request_id,content,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('message','request','body',1,1,1)`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('pending','message','channel','channel','fake',1,'pending','{}','hash',1,1,1,1)`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('retry','message','channel','channel','fake',1,'retry','{}','hash',1,1,1,1)`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('done','message','channel','channel','fake',1,'succeeded','{}','hash',1,1,1,1)`,
	} {
		if _, err := database.Write.ExecContext(ctx, statement); err != nil {
			t.Fatalf("prepare old database: %v", err)
		}
	}
	if err := Migrate(ctx, database.Write); err != nil {
		t.Fatal(err)
	}
	var counter, actual int
	if err := database.Read.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&counter); err != nil {
		t.Fatal(err)
	}
	if err := database.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if counter != 2 || counter != actual {
		t.Fatalf("counter=%d actual=%d", counter, actual)
	}
}

// 只载入指定版本之前（含该版本）的真实迁移，保留对应后端的授权和触发器。
func migrateThrough(t *testing.T, db *Database, version int) {
	t.Helper()
	files := db.files()
	entries, err := migrationFiles(files)
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if entry.version > version {
			break
		}
		data, err := fs.ReadFile(files, entry.filename)
		if err != nil {
			t.Fatal(err)
		}
		old[entry.filename] = &fstest.MapFile{Data: data}
	}
	if db.Postgres() {
		err = db.migratePostgres(t.Context(), old, nil)
	} else {
		err = migrateFS(t.Context(), db.Write, old)
	}
	if err != nil {
		t.Fatalf("migrate through %04d: %v", version, err)
	}
}

func TestExistingInstallQueueMigration(t *testing.T) {
	ctx := t.Context()
	db, err := ConnectWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// 从拆分历史和活跃索引之前的结构开始。升级不能使旧租约失效或丢失待领任务。
	if db.Postgres() {
		migrateThrough(t, db, 2)
	} else {
		migrateThrough(t, db, 24)
	}
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "c", "first", "normal", true, 3, now)
	seedQueueDelivery(t, db, "d", "lost", "normal", true, 3, now.Add(-time.Minute))
	// 用旧版字段预置在途状态，避免在迁移前执行依赖新版字段的领取语句。
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='processing',attempt_count=1,lease_owner='a',
	    lease_token='lease-'||id,lease_until_ms=CASE id WHEN 'first' THEN CAST(? AS BIGINT) ELSE CAST(? AS BIGINT) END,
	    first_attempt_at_ms=created_at_ms WHERE id IN ('first','lost')`, millis(now.Add(time.Minute)), millis(now.Add(-time.Second))); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`INSERT INTO delivery_attempts(id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms)
	    SELECT id||':1',id,1,lease_token,created_at_ms,'running',created_at_ms FROM deliveries WHERE id IN ('first','lost')`); err != nil {
		t.Fatal(err)
	}
	seedAdditionalDelivery(t, db, "c", "next", "normal", 3, now, nil)
	for range 2 {
		if err := db.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
	}
	assertPendingCounter(t, db, 1)
	store := QueueStore{DB: db}
	due, err := store.DiscoverDue(ctx, now)
	if err != nil || len(due) != 1 || due[0] != "c" {
		t.Fatalf("due after migration: %v %v", due, err)
	}
	result := queue.Completion{ChannelID: "c", MessageID: "message-first", DeliveryID: "first", LeaseToken: "lease-first", FinishedAt: now, Outcome: "success"}
	req := queue.ClaimRequest{ChannelID: "c", Owner: "a", Limit: 1, Now: now, LeaseUntil: now.Add(time.Minute)}
	next, err := store.CompleteAndClaim(ctx, []queue.Completion{result}, req)
	if err != nil || len(next) != 1 || next[0].ID != "next" {
		t.Fatalf("refill after migration: %v %v", next, err)
	}
	assertPendingCounter(t, db, 0)
	if n, err := store.RecoverExpired(ctx, now, 1000, func(int, retrypolicy.Policy) time.Duration { return time.Second }); err != nil || n != 1 {
		t.Fatalf("recover after migration: %d %v", n, err)
	}
	assertPendingCounter(t, db, 1)
	assertDeliveryStatus(t, db.Read, "first", "succeeded")
	assertDeliveryStatus(t, db.Read, "next", "processing")
	assertDeliveryStatus(t, db.Read, "lost", "retry")
	// 恢复租约让原本空闲的通道重新进入对账范围，重试到期前不能唤醒。
	if due, err = store.DiscoverDue(ctx, now); err != nil || len(due) != 0 {
		t.Fatalf("retry not due yet: %v %v", due, err)
	}
	if due, err = store.DiscoverDue(ctx, now.Add(time.Second)); err != nil || len(due) != 1 || due[0] != "d" {
		t.Fatalf("due after lease recovery: %v %v", due, err)
	}
}

func TestQueueClaimPlanRetainsChannelDueIndex(t *testing.T) {
	database := openSQLiteDatabase(t)
	rows, err := database.Read.Query("EXPLAIN QUERY PLAN "+database.queueQueries.wake, 1, "channel")
	if err != nil {
		t.Fatal(err)
	}
	var plan strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
	}
	if !strings.Contains(plan.String(), "idx_deliveries_channel_due") || strings.Contains(plan.String(), "TEMP B-TREE") {
		t.Fatalf("next wake query plan=%s", plan.String())
	}
	if err := rows.Close(); err != nil {
		t.Fatal(err)
	}
	var globalDue int
	if err := database.Read.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type='index' AND name='idx_deliveries_due'`).Scan(&globalDue); err != nil {
		t.Fatal(err)
	}
	if globalDue != 1 {
		t.Fatalf("idx_deliveries_due count=%d", globalDue)
	}

	rows, err = database.Read.Query("EXPLAIN QUERY PLAN "+(QueueStore{DB: database}).expiredCandidates(), 1, queue.ExpiryBatchSize)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan.Reset()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
	}
	expiryPlan := plan.String()
	if messagesAt, deliveriesAt := strings.Index(expiryPlan, "idx_messages_expires"), strings.Index(expiryPlan, "idx_deliveries_message"); messagesAt < 0 || deliveriesAt < 0 || messagesAt > deliveriesAt {
		t.Fatalf("expired query plan=%s", plan.String())
	}

	rows, err = database.Read.Query(`EXPLAIN QUERY PLAN SELECT d.id FROM deliveries d INDEXED BY idx_deliveries_test_due WHERE d.channel_id=? AND d.kind='test' AND d.status IN ('pending','retry') AND d.available_at_ms<=? ORDER BY d.priority DESC,d.available_at_ms,d.created_at_ms LIMIT 32`, "channel", 1)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	plan.Reset()
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			t.Fatal(err)
		}
		plan.WriteString(detail)
	}
	if !strings.Contains(plan.String(), "idx_deliveries_test_due") {
		t.Fatalf("disabled channel claim plan=%s", plan.String())
	}
}

func TestCheckReadyFailsWhenWritePoolOrDataDirectoryUnavailable(t *testing.T) {
	database := openSQLiteDatabase(t)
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
	database := openSQLiteDatabase(t)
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
	database := openSQLiteDatabase(t)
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

func TestRetryPolicyMigrationUpgradesExistingDeliveries(t *testing.T) {
	ctx := context.Background()
	database, err := Connect(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer database.Close()

	migrateThrough(t, database, 5)
	for _, statement := range []string{
		`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('channel','channel','fake',1,1,1,1)`,
		`INSERT INTO messages(id,request_id,content,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('message','request','body',1,1,1)`,
		`INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('existing','message','channel','channel','fake',1,'pending','{}','hash',1,1,1,1)`,
	} {
		if _, err := database.Write.ExecContext(ctx, statement); err != nil {
			t.Fatalf("prepare old database: %v", err)
		}
	}

	if err := Migrate(ctx, database.Write); err != nil {
		t.Fatalf("apply 0006: %v", err)
	}
	var policyID string
	if err := database.Write.QueryRowContext(ctx, `SELECT retry_policy_id FROM deliveries WHERE id='existing'`).Scan(&policyID); err != nil {
		t.Fatal(err)
	}
	if policyID != "legacy-v1" {
		t.Fatalf("existing retry_policy_id = %q, want legacy-v1", policyID)
	}
	if _, err := database.Write.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('defaulted','message','channel','channel','fake',1,'pending','{}','hash',1,1,1,1)`); err != nil {
		t.Fatalf("insert with default retry policy: %v", err)
	}
	if err := database.Write.QueryRowContext(ctx, `SELECT retry_policy_id FROM deliveries WHERE id='defaulted'`).Scan(&policyID); err != nil {
		t.Fatal(err)
	}
	if policyID != "legacy-v1" {
		t.Fatalf("default retry_policy_id = %q, want legacy-v1", policyID)
	}
	if _, err := database.Write.ExecContext(ctx, `UPDATE deliveries SET retry_policy_id=NULL WHERE id='existing'`); err == nil || !strings.Contains(err.Error(), "NOT NULL") {
		t.Fatalf("NULL retry policy error = %v", err)
	}
	if _, err := database.Write.ExecContext(ctx, `UPDATE deliveries SET retry_policy_id='missing' WHERE id='existing'`); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("invalid retry policy error = %v", err)
	}
}

func TestMigrationForeignKeyViolationRollsBackAndRestoresEnforcement(t *testing.T) {
	ctx := context.Background()
	database, err := Connect(ctx, t.TempDir())
	if err != nil {
		t.Fatalf("Connect() error = %v", err)
	}
	defer database.Close()
	files := fstest.MapFS{
		"0001_base.sql": &fstest.MapFile{Data: []byte(`CREATE TABLE schema_migrations (version INTEGER PRIMARY KEY, name TEXT NOT NULL, applied_at_ms INTEGER NOT NULL) STRICT; CREATE TABLE parents (id INTEGER PRIMARY KEY);`)},
		"0002_bad.sql":  &fstest.MapFile{Data: []byte(`CREATE TABLE children (id INTEGER PRIMARY KEY, parent_id INTEGER NOT NULL REFERENCES parents(id)); INSERT INTO children(id,parent_id) VALUES(1,99);`)},
	}
	if err := migrateFS(ctx, database.Write, fs.FS(files)); err == nil || !strings.Contains(err.Error(), "foreign key violation") {
		t.Fatalf("migrateFS() error = %v, want foreign key violation", err)
	}
	var tableCount, versionCount, foreignKeys int
	if err := database.Write.QueryRowContext(ctx, `SELECT count(*) FROM sqlite_master WHERE type='table' AND name='children'`).Scan(&tableCount); err != nil {
		t.Fatal(err)
	}
	if err := database.Write.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations WHERE version=2`).Scan(&versionCount); err != nil {
		t.Fatal(err)
	}
	if err := database.Write.QueryRowContext(ctx, `PRAGMA foreign_keys`).Scan(&foreignKeys); err != nil {
		t.Fatal(err)
	}
	if tableCount != 0 || versionCount != 0 || foreignKeys != 1 {
		t.Fatalf("rollback state: table=%d version=%d foreign_keys=%d", tableCount, versionCount, foreignKeys)
	}
}

func TestFTSTriggersSynchronizeInsertUpdateDelete(t *testing.T) {
	ctx := context.Background()
	database := openSQLiteDatabase(t)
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
	database := openSQLiteDatabase(t)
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
	database := openSQLiteDatabase(t)
	if _, err := database.Read.Exec("INSERT INTO app_settings(key, value_json, updated_at_ms) VALUES (?, ?, ?)", "blocked", `{}`, 1); err == nil {
		t.Fatal("write through read pool succeeded")
	}
}

func openTestDatabase(t *testing.T) *Database {
	t.Helper()
	return openDatabaseFor(t, testdb.Options(t))
}

func openSQLiteDatabase(t *testing.T) *Database {
	t.Helper()
	return openDatabaseFor(t, config.Database{Driver: config.SQLite})
}

func openDatabaseFor(t *testing.T, options config.Database) *Database {
	t.Helper()
	database, err := OpenWith(context.Background(), t.TempDir(), options)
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

func TestMessageCallerMigration(t *testing.T) {
	db := openSQLiteDatabase(t)
	ctx := context.Background()
	for _, stmt := range []string{
		`ALTER TABLE messages DROP COLUMN caller_ip`,
		`ALTER TABLE messages DROP COLUMN token_name_snapshot`,
		`DELETE FROM schema_migrations WHERE version=8`,
		`INSERT INTO api_tokens(id,name,token_prefix,token_hash,created_at_ms,updated_at_ms) VALUES('token','监控','prefix',x'01',1,1)`,
		`INSERT INTO messages(id,api_token_id,request_id,content,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('old','token','req','body',1,1,1),('system',NULL,'req2','body',1,1,1)`,
	} {
		if _, err := db.Write.ExecContext(ctx, stmt); err != nil {
			t.Fatal(err)
		}
	}
	if err := Migrate(ctx, db.Write); err != nil {
		t.Fatal(err)
	}
	store := ManagementStore{DB: db}
	for id, want := range map[string]string{"old": "监控", "system": ""} {
		msg, err := store.Message(ctx, id)
		if err != nil || msg.TokenName != want || msg.CallerIP != "" {
			t.Fatalf("%s: token=%q ip=%q err=%v", id, msg.TokenName, msg.CallerIP, err)
		}
	}
}

func TestSQLiteConnectionSettingsAcrossPool(t *testing.T) {
	db := openSQLiteDatabase(t)
	ctx := t.Context()
	for _, pool := range []*sql.DB{db.Write, db.Read} {
		// 同时持有所有连接，避免只验证连接池重复借出的第一条连接。
		for range pool.Stats().MaxOpenConnections {
			conn, err := pool.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			queryOnly := 0
			if pool == db.Read {
				queryOnly = 1
			}
			for name, want := range map[string]int{"query_only": queryOnly, "synchronous": 2, "foreign_keys": 1, "busy_timeout": 5000, "cache_size": -20000, "temp_store": 2, "wal_autocheckpoint": 1000, "journal_size_limit": 67108864} {
				var got int
				if err := conn.QueryRowContext(ctx, "PRAGMA "+name).Scan(&got); err != nil || got != want {
					t.Fatalf("%s=%d want %d err=%v", name, got, want, err)
				}
			}
		}
	}
}

// 用真实的 V3 表结构验证升级，确保废止旧身份时不影响投递配置与手机配对。
func TestAgentV4Migration(t *testing.T) {
	ctx := t.Context()
	db, err := Connect(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	migrateThrough(t, db, 21)
	if _, err = db.Write.Exec(`
    INSERT INTO agent_identity VALUES(1,1,x'10',x'20');
    INSERT INTO agents(id,group_id,name,config,auth_public_key,spki) VALUES('remote','default','old','{"delivery":true}',zeroblob(32),'oldpin');
    INSERT INTO agents(id,group_id,name,config,join_hash,join_until) VALUES('pending','default','pending','{}',zeroblob(32),1234);
    INSERT INTO agents(id,group_id,name,config,node_type,embedded_enabled,spki) VALUES('EMBEDDED000000000000000000','default','local','{}','embedded',1,'localpin');
    INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('phone','mobile','notifyrelay',1,1,1,1);
    INSERT INTO push_devices(id,channel_id,cipher_version,nonce,ciphertext,paired_at_ms) VALUES('phone','phone',1,x'30',x'40',100);`); err != nil {
		t.Fatal(err)
	}
	if err = Migrate(ctx, db.Write); err != nil {
		t.Fatal(err)
	}
	var ok bool
	if err = db.Read.QueryRow(`SELECT
        NOT EXISTS (SELECT 1 FROM agent_identity) AND
        EXISTS (SELECT 1 FROM agents WHERE id='remote' AND group_id='default' AND auth_public_key IS NULL AND json_extract(config,'$.delivery')) AND
        EXISTS (SELECT 1 FROM agents WHERE id='pending' AND join_hash IS NULL AND join_until IS NULL) AND
        EXISTS (SELECT 1 FROM agents WHERE embedded_enabled AND spki='localpin') AND
        EXISTS (SELECT 1 FROM push_devices WHERE id='phone' AND paired_at_ms=100 AND ciphertext=x'40')`).Scan(&ok); err != nil || !ok {
		t.Fatalf("unexpected V4 migration state: %t %v", ok, err)
	}
	if _, err = db.Write.Exec("UPDATE agents SET auth_public_key=zeroblob(32) WHERE id='remote'"); err == nil {
		t.Fatal("accepted old public key")
	}
	if _, err = db.Write.Exec("UPDATE agents SET auth_public_key=zeroblob(1952) WHERE id='remote'"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Write.Exec("UPDATE agents SET auth_public_key=zeroblob(1952) WHERE id='pending'"); err == nil {
		t.Fatal("accepted duplicate public key")
	}
}
