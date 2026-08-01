package maintenance

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/events"
	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/operations"
	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
)

func testService(t *testing.T) (*Service, *storage.Database) {
	t.Helper()
	directory := t.TempDir()
	db, err := storage.Open(context.Background(), directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	settings := func(context.Context) (management.Settings, error) {
		return management.Settings{CompletedDays: 7, DeadDays: 30, AuditDays: 90, MinFreeDiskBytes: 1, MinFreeDiskPercent: .1}, nil
	}
	monitor := operations.NewDiskMonitor(db.Path, nil)
	monitor.Refresh(context.Background())
	return New(db, directory, clock.Fixed{Time: now}, settings, monitor, nil, nil, slog.New(slog.NewJSONHandler(io.Discard, nil))), db
}

func TestRetentionDeletesInBatchesAndPreservesActiveDelivery(t *testing.T) {
	service, db := testService(t)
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

func TestOnlineBackupVerifyOverwriteAndSymlinkProtection(t *testing.T) {
	service, db := testService(t)
	ctx := context.Background()
	output := filepath.Join(t.TempDir(), "notifyrelay-20260801T120000.db")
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
	item, err := service.CreateBackup(ctx, "")
	if err != nil {
		t.Fatalf("generated API backup: %v", err)
	}
	if !backupName.MatchString(item.Name) {
		t.Fatalf("unsafe generated name %q", item.Name)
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
		if event.Type != "system.warning" || event.Data["code"] != "DISK_CRITICAL" {
			t.Fatalf("event=%+v", event)
		}
		if _, exists := event.Data["error"]; exists {
			t.Fatal("warning leaked error text")
		}
	case <-time.After(time.Second):
		t.Fatal("warning was not published")
	}
}
