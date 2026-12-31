package maintenance

import (
	"context"
	"database/sql"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/events"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func testService(t *testing.T) (*Service, *storage.Database) {
	t.Helper()
	return newTestService(t, config.Database{Driver: config.SQLite})
}

func newTestService(t testing.TB, options config.Database) (*Service, *storage.Database) {
	t.Helper()
	directory := t.TempDir()
	db, err := storage.OpenWith(context.Background(), directory, options)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	settings := func(context.Context) (management.Settings, error) {
		return management.Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, MaxDatabaseBytes: 5 << 30, MinFreeDiskBytes: 1, MinFreeDiskPercent: .1}, nil
	}
	monitor := operations.NewDiskMonitor(db.Path, nil)
	if db.Postgres() {
		monitor = operations.NewDiskMonitor(db.DataDir, operations.PostgresProbe{DB: db.Read})
	}
	monitor.Refresh(context.Background())
	return New(db, directory, clock.Fixed{Time: now}, settings, monitor, nil, nil, slog.New(slog.NewJSONHandler(io.Discard, nil))), db
}

func TestRetentionDeletesInBatchesAndPreservesActiveDelivery(t *testing.T) {
	service, db := newTestService(t, testdb.Options(t))
	ctx := context.Background()
	old := time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC).UnixMilli()
	tx, err := db.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 1001; i++ {
		_, err = tx.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,'no_route',?,?,?)`, "old-"+time.UnixMilli(int64(i)).Format("150405.000000000"), "request", "content", old, old, old)
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err = tx.Exec(`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('channel','channel','fake',1,1,?,?)`, old, old)
	if err == nil {
		_, err = tx.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('active','request','content','routed',?,?,?)`, old, old, old)
	}
	if err == nil {
		_, err = tx.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('delivery','active','channel','normal','channel','fake',1,'processing','{}','hash',8,?,?,?)`, old, old, old)
	}
	if err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
	deleted, err := service.RunRetentionOnce(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if deleted != 1001 {
		t.Fatalf("deleted=%d want 1001", deleted)
	}
	var active int
	if err := db.Read.QueryRow(`SELECT count(*) FROM messages WHERE id='active'`).Scan(&active); err != nil || active != 1 {
		t.Fatalf("active=%d err=%v", active, err)
	}
}

func TestRetentionDigestOutcomesAndMessageKinds(t *testing.T) {
	service, db := newTestService(t, testdb.Options(t))
	ctx := context.Background()
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	old8, old31 := now.AddDate(0, 0, -8).UnixMilli(), now.AddDate(0, 0, -31).UnixMilli()
	tx, err := db.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	seedRetentionGraph(t, tx, old31)

	// A pure digest source and its system output expire after a successful flush.
	insertRetentionMessage(t, tx, "src-success", "aggregated", "api", old8)
	insertRetentionMessage(t, tx, "out-success", "completed", "system:digest", old8)
	insertRetentionDelivery(t, tx, "delivery-success", "out-success", "system", "succeeded", old8, false)
	insertRetentionBucket(t, tx, "bucket-success", "flushed", "out-success", old8)
	linkRetentionDigest(t, tx, "src-success", "bucket-success", old8)

	// Dead output history uses dead retention, not completed retention.
	for _, item := range []struct {
		id string
		at int64
	}{{"young", old8}, {"old", old31}} {
		insertRetentionMessage(t, tx, "src-dead-"+item.id, "aggregated", "api", item.at)
		insertRetentionMessage(t, tx, "out-dead-"+item.id, "failed", "system:digest", item.at)
		insertRetentionDelivery(t, tx, "delivery-dead-"+item.id, "out-dead-"+item.id, "system", "dead", item.at, false)
		insertRetentionBucket(t, tx, "bucket-dead-"+item.id, "flushed", "out-dead-"+item.id, item.at)
		linkRetentionDigest(t, tx, "src-dead-"+item.id, "bucket-dead-"+item.id, item.at)
	}

	// Active/error buckets retain source samples regardless of age.
	for _, status := range []string{"open", "processing", "error"} {
		id := "src-" + status
		insertRetentionMessage(t, tx, id, "aggregated", "api", old31)
		insertRetentionBucket(t, tx, "bucket-"+status, status, "", old31)
		linkRetentionDigest(t, tx, id, "bucket-"+status, old31)
	}
	if _, err := tx.Exec(`UPDATE digest_buckets SET lease_owner='owner',lease_token='lease',lease_until_ms=? WHERE id='bucket-processing'`, now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	// 第一页全部受未结束的摘要保护，后面仍有到期记录，清理游标必须继续推进。
	if _, err := tx.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<?)
	 INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms)
	 SELECT 'held-'||n,'request','content','aggregated',?,?,? FROM seq`, retentionPage, old31-1, old31-1, old31-1); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO message_digest_targets(message_id,bucket_id,route_target_id,created_at_ms)
	 SELECT id,'bucket-open','retention-target',updated_at_ms FROM messages WHERE id LIKE 'held-%'`); err != nil {
		t.Fatal(err)
	}
	insertRetentionMessage(t, tx, "src-cancelled-bucket", "aggregated", "api", old8)
	insertRetentionBucket(t, tx, "bucket-cancelled", "cancelled", "", old8)
	linkRetentionDigest(t, tx, "src-cancelled-bucket", "bucket-cancelled", old8)

	// Partial without dead is completed retention; active leases are excluded.
	insertRetentionMessage(t, tx, "partial-terminal", "partial", "api", old8)
	insertRetentionDelivery(t, tx, "partial-success", "partial-terminal", "normal", "succeeded", old8, false)
	insertRetentionDelivery(t, tx, "partial-cancel", "partial-terminal", "normal", "cancelled", old8, false)
	insertRetentionMessage(t, tx, "active-lease", "routed", "api", old31)
	insertRetentionDelivery(t, tx, "active-delivery", "active-lease", "normal", "processing", old31, true)
	if _, err := tx.Exec(`UPDATE deliveries SET lease_until_ms=? WHERE id='active-delivery'`, now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}

	// Normal and test outputs follow their terminal Message outcome.
	insertRetentionMessage(t, tx, "normal-terminal", "completed", "api", old8)
	insertRetentionDelivery(t, tx, "normal-delivery", "normal-terminal", "normal", "succeeded", old8, false)
	insertRetentionMessage(t, tx, "test-terminal", "completed", "system:channel_test", old8)
	insertRetentionDelivery(t, tx, "test-delivery", "test-terminal", "test", "succeeded", old8, false)

	// Old no-route idempotency records expire and release the unique key.
	_, err = tx.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,allowed_channel_ids_json,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('token','token','prefix',?,'[]','[]',1,1,?,?)`, []byte{1}, old31, old31)
	if err != nil {
		t.Fatal(err)
	}
	_, err = tx.Exec(`INSERT INTO messages(id,api_token_id,request_id,idempotency_key,idempotency_hash,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('idem-old','token','request','same-key','hash','content','no_route',?,?,?)`, old8, old8, old8)
	if err != nil {
		t.Fatal(err)
	}
	if db.Postgres() {
		insertRetentionMessage(t, tx, "replaying", "failed", "api", old31)
		insertRetentionDelivery(t, tx, "dead-original", "replaying", "normal", "dead", old31, false)
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}

	if db.Postgres() {
		// 重放尚未提交时，清理事务的快照只看得到过期死信，必须跳过已被引用的消息。
		replay, err := db.Write.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		defer replay.Rollback()
		insertRetentionDelivery(t, replay, "new-pending", "replaying", "normal", "pending", now.UnixMilli(), false)
		if _, err = service.RunRetentionOnce(ctx); err != nil {
			t.Fatal(err)
		}
		if err = replay.Commit(); err != nil {
			t.Fatal(err)
		}
		assertRowCount(t, db, "deliveries", "new-pending", 1)
	}
	if _, err := service.RunRetentionOnce(ctx); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"src-success", "out-success", "src-dead-old", "out-dead-old", "src-cancelled-bucket", "partial-terminal", "normal-terminal", "test-terminal", "idem-old"} {
		assertRowCount(t, db, "messages", id, 0)
	}
	for _, id := range []string{"bucket-success", "bucket-dead-old", "bucket-cancelled"} {
		assertRowCount(t, db, "digest_buckets", id, 0)
	}
	for _, id := range []string{"src-dead-young", "out-dead-young", "src-open", "src-processing", "src-error", "active-lease", "held-1"} {
		assertRowCount(t, db, "messages", id, 1)
	}
	for _, id := range []string{"bucket-dead-young", "bucket-open", "bucket-processing", "bucket-error"} {
		assertRowCount(t, db, "digest_buckets", id, 1)
	}
	assertRowCount(t, db, "deliveries", "active-delivery", 1)
	if _, err := db.Write.Exec(`INSERT INTO messages(id,api_token_id,request_id,idempotency_key,idempotency_hash,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('idem-new','token','request','same-key','new-hash','content','no_route',?,?,?)`, now.UnixMilli(), now.UnixMilli(), now.UnixMilli()); err != nil {
		t.Fatalf("idempotency key was not released: %v", err)
	}
}

func seedRetentionGraph(t *testing.T, tx *sql.Tx, at int64) {
	t.Helper()
	statements := []string{
		`INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('retention-channel','channel','fake',1,1,?,?)`,
		`INSERT INTO message_templates(id,name,provider_type,format,body_template,created_at_ms,updated_at_ms) VALUES('retention-template','template','fake','text','body',?,?)`,
		`INSERT INTO routing_rules(id,name,match_json,created_at_ms,updated_at_ms) VALUES('retention-rule','rule','{}',?,?)`,
		`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,delivery_mode,aggregate_window_ms,aggregate_key_template,created_at_ms,updated_at_ms) VALUES('retention-target','retention-rule','retention-channel','retention-template','digest',60000,'key',?,?)`,
	}
	for _, statement := range statements {
		if _, err := tx.Exec(statement, at, at); err != nil {
			t.Fatal(err)
		}
	}
}

func insertRetentionMessage(t *testing.T, tx *sql.Tx, id, status, source string, at int64) {
	t.Helper()
	if _, err := tx.Exec(`INSERT INTO messages(id,request_id,source,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,'request',?,'content',?,?,?,?)`, id, source, status, at, at, at); err != nil {
		t.Fatal(err)
	}
}
func insertRetentionDelivery(t *testing.T, tx *sql.Tx, id, messageID, kind, status string, at int64, leased bool) {
	t.Helper()
	leaseOwner, leaseToken, leaseUntil := any(nil), any(nil), any(nil)
	if leased {
		leaseOwner, leaseToken, leaseUntil = "owner", "lease", at+int64(time.Hour/time.Millisecond)
	}
	if _, err := tx.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,lease_owner,lease_token,lease_until_ms,created_at_ms,updated_at_ms) VALUES(?,?,'retention-channel',?,'channel','fake',1,?,'{}','hash',8,?,?,?,?,?,?)`, id, messageID, kind, status, at, leaseOwner, leaseToken, leaseUntil, at, at); err != nil {
		t.Fatal(err)
	}
}
func insertRetentionBucket(t *testing.T, tx *sql.Tx, id, status, outputID string, at int64) {
	t.Helper()
	var output any
	if outputID != "" {
		output = outputID
	}
	if _, err := tx.Exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,max_items,output_message_id,created_at_ms,updated_at_ms) VALUES(?,'retention-target','retention-channel','retention-template',?, ?, ?, ?,100,?,?,?)`, id, id, at-60000, at, status, output, at, at); err != nil {
		t.Fatal(err)
	}
}
func linkRetentionDigest(t *testing.T, tx *sql.Tx, messageID, bucketID string, at int64) {
	t.Helper()
	if _, err := tx.Exec(`INSERT INTO message_digest_targets(message_id,bucket_id,route_target_id,created_at_ms) VALUES(?,?,'retention-target',?)`, messageID, bucketID, at); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO digest_bucket_items(bucket_id,message_id,sequence_no,created_at_ms) VALUES(?,?,1,?)`, bucketID, messageID, at); err != nil {
		t.Fatal(err)
	}
}
func assertRowCount(t *testing.T, db *storage.Database, table, id string, want int) {
	t.Helper()
	var got int
	if err := db.Read.QueryRow(`SELECT count(*) FROM `+table+` WHERE id=?`, id).Scan(&got); err != nil || got != want {
		t.Fatalf("%s %s count=%d want=%d err=%v", table, id, got, want, err)
	}
}

func TestOnlineBackupVerifyOverwriteAndSymlinkProtection(t *testing.T) {
	service, db := testService(t)
	ctx := context.Background()
	previousUmask := syscall.Umask(0o022)
	defer syscall.Umask(previousUmask)
	cliParent := filepath.Join(t.TempDir(), "cli-output")
	if err := os.Mkdir(cliParent, 0o755); err != nil {
		t.Fatal(err)
	}
	output := filepath.Join(cliParent, "notifyrelay-20260801T120000.db")
	stop := make(chan struct{})
	var writes sync.WaitGroup
	writes.Add(1)
	go func() {
		defer writes.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
				_, _ = db.Write.Exec(`INSERT INTO audit_logs(id,actor_type,action,resource_type,created_at_ms) VALUES(?, 'system','test','test',?)`, time.Now().String(), time.Now().UnixMilli())
			}
		}
	}()
	if err := CreateFile(ctx, db, output); err != nil {
		close(stop)
		writes.Wait()
		t.Fatal(err)
	}
	close(stop)
	writes.Wait()
	if err := Verify(ctx, output); err != nil {
		t.Fatal(err)
	}
	assertMode(t, output, 0o600)
	assertMode(t, cliParent, 0o755)
	for _, sidecar := range []string{output + "-wal", output + "-shm"} {
		if _, err := os.Stat(sidecar); !os.IsNotExist(err) {
			t.Fatalf("verify left sidecar %s", sidecar)
		}
	}
	if err := CreateFile(ctx, db, output); err == nil {
		t.Fatal("backup overwrite succeeded")
	}
	realDir := t.TempDir()
	link := filepath.Join(t.TempDir(), "linked")
	if err := os.Symlink(realDir, link); err != nil {
		t.Fatal(err)
	}
	if err := CreateFile(ctx, db, filepath.Join(link, "backup.db")); err == nil {
		t.Fatal("symlink parent accepted")
	}
	apiDirectory := filepath.Join(service.dataDir, "backups")
	if err := os.Mkdir(apiDirectory, 0o755); err != nil {
		t.Fatal(err)
	}
	// 复制期间一直持有唯一写连接，快照只能包含已提交的记录。
	const insert = `INSERT INTO audit_logs(id,actor_type,action,resource_type,created_at_ms)
	    VALUES(?, 'system','test','test',1)`
	if _, err := db.Write.Exec(insert, "committed"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Write.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err = tx.Exec(insert, "pending"); err != nil {
		t.Fatal(err)
	}
	backupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	item, err := service.CreateBackup(backupCtx, "")
	if err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	snapshot, err := sql.Open("sqlite", storage.VerifyDSN(filepath.Join(apiDirectory, item.Name)))
	if err != nil {
		t.Fatal(err)
	}
	defer snapshot.Close()
	var ids string
	if err = snapshot.QueryRow(`SELECT group_concat(id) FROM audit_logs WHERE id IN ('committed','pending')`).Scan(&ids); err != nil || ids != "committed" {
		t.Fatalf("snapshot ids=%q error=%v", ids, err)
	}
	if !backupName.MatchString(item.Name) {
		t.Fatalf("unsafe generated name %q", item.Name)
	}
	assertMode(t, apiDirectory, 0o700)
	assertMode(t, filepath.Join(apiDirectory, item.Name), 0o600)
	symlinkName := "notifyrelay-20260801T120000-99.db"
	if err := os.Symlink(output, filepath.Join(apiDirectory, symlinkName)); err != nil {
		t.Fatal(err)
	}
	items, err := service.ListBackups()
	if err != nil {
		t.Fatal(err)
	}
	for _, listed := range items {
		if listed.Name == symlinkName {
			t.Fatal("backup list followed symlink entry")
		}
	}
}

func TestAPIBackupDirectoryRejectsSymlink(t *testing.T) {
	service, _ := testService(t)
	if err := os.Symlink(t.TempDir(), filepath.Join(service.dataDir, "backups")); err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateBackup(context.Background(), ""); err == nil {
		t.Fatal("API backup accepted symlink directory")
	}
	if _, err := service.ListBackups(); err == nil {
		t.Fatal("backup list accepted symlink directory")
	}
}

func assertMode(t *testing.T, path string, want os.FileMode) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("%s mode=%04o want=%04o", path, got, want)
	}
}

func TestCheckpointAndIntegritySerialize(t *testing.T) {
	service, _ := testService(t)
	ctx := context.Background()
	var group sync.WaitGroup
	errors := make(chan error, 2)
	group.Add(2)
	go func() { defer group.Done(); _, err := service.Checkpoint(ctx); errors <- err }()
	go func() {
		defer group.Done()
		result, err := service.IntegrityCheck(ctx)
		if err == nil && result != "ok" {
			err = fmt.Errorf("result=%s", result)
		}
		errors <- err
	}()
	group.Wait()
	close(errors)
	for err := range errors {
		if err != nil {
			t.Fatal(err)
		}
	}
}

type criticalProbe struct{}

func (criticalProbe) Probe(context.Context, string) operations.DiskSnapshot {
	return operations.DiskSnapshot{FreeBytes: 0, TotalBytes: 100}
}

func TestCriticalDiskPublishesSafeWarning(t *testing.T) {
	service, db := testService(t)
	bus := events.NewBus()
	stream, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	service.monitor = operations.NewDiskMonitor(db.Path, criticalProbe{})
	service.events = bus
	service.RefreshDisk(context.Background())
	select {
	case event := <-stream:
		if event.Type != "system.warning" || event.Data["code"] != "STORAGE_CRITICAL" {
			t.Fatalf("event=%+v", event)
		}
		if _, exists := event.Data["error"]; exists {
			t.Fatal("warning leaked error text")
		}
	case <-time.After(time.Second):
		t.Fatal("warning was not published")
	}
}

type sizeProbe struct{}

func (sizeProbe) Probe(context.Context, string) operations.DiskSnapshot {
	return operations.DiskSnapshot{DatabaseBytes: 100, FreeBytes: 1000, TotalBytes: 1000}
}

func TestDatabaseSizeProtectionPublishesRateLimitedWarning(t *testing.T) {
	service, db := testService(t)
	service.settings = func(context.Context) (management.Settings, error) {
		return management.Settings{MaxDatabaseBytes: 100, MinFreeDiskBytes: 1, MinFreeDiskPercent: 1}, nil
	}
	service.monitor = operations.NewDiskMonitor(db.Path, sizeProbe{})
	bus := events.NewBus()
	stream, unsubscribe := bus.Subscribe()
	defer unsubscribe()
	service.events = bus
	service.RefreshDisk(context.Background())
	service.RefreshDisk(context.Background())
	event := <-stream
	if event.Data["reason"] != "database_size" {
		t.Fatalf("event=%+v", event)
	}
	select {
	case duplicate := <-stream:
		t.Fatalf("duplicate warning=%+v", duplicate)
	default:
	}
}
