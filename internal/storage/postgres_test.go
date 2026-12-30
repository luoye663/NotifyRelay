package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"testing"
	"testing/fstest"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

func TestPostgresMigrationAtomicity(t *testing.T) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		t.Skip("requires PostgreSQL")
	}
	db := openTestDatabase(t)
	ctx := t.Context()
	if err := db.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	var before postgres.Archive
	if err := db.Read.QueryRowContext(ctx, `SELECT instance_id::text,generation,
		(SELECT max(version) FROM schema_migrations) FROM installation WHERE id=1`).
		Scan(&before.Instance, &before.Generation, &before.Version); err != nil {
		t.Fatal(err)
	}
	var separate bool
	if err := db.Read.QueryRowContext(ctx, "SELECT current_user::regrole<>nspowner FROM pg_namespace WHERE nspname='notifyrelay'").Scan(&separate); err != nil {
		t.Fatal(err)
	}
	if separate {
		if _, err := db.Write.ExecContext(ctx, "UPDATE installation SET generation='tampered'"); err == nil {
			t.Fatal("runtime can change upgrade state")
		}
		if _, err := db.Write.ExecContext(ctx, "CREATE TABLE unexpected(id int)"); err == nil {
			t.Fatal("runtime can create tables")
		}
	}
	trial := postgres.NewTrial(db.Options, before)
	// 在当前版本之后模拟连续两次迁移，确保失败会回滚前一条 DDL 和试运行标记。
	items, err := migrationFiles(db.files())
	if err != nil {
		t.Fatal(err)
	}
	files := fstest.MapFS{}
	for _, item := range items {
		files[item.filename] = &fstest.MapFile{}
	}
	failed := fmt.Sprintf("%04d_failed.sql", before.Version+2)
	files[fmt.Sprintf("%04d_next.sql", before.Version+1)] = &fstest.MapFile{Data: []byte("CREATE TABLE added(id int)")}
	files[failed] = &fstest.MapFile{Data: []byte("SELECT 1/0")}
	if err := db.migratePostgres(ctx, files, &trial); err == nil {
		t.Fatal("invalid migration succeeded")
	}
	var unchanged bool
	if err := db.Read.QueryRowContext(ctx, `SELECT generation=? AND to_regclass('notifyrelay.added') IS NULL AND
        (SELECT max(version) FROM schema_migrations)=? FROM installation`, before.Generation, before.Version).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("rollback = %v %v", unchanged, err)
	}
	delete(files, failed)
	if err := db.migratePostgres(ctx, files, &trial); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err == nil {
		t.Fatal("older version silently accepted an unknown migration")
	}
}

func TestPostgresExpirySkipsLockedDelivery(t *testing.T) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		t.Skip("requires PostgreSQL")
	}
	db := openTestDatabase(t)
	now := time.Now()
	seedQueueDelivery(t, db, "ch", "busy", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "ch", "free", "normal", 3, now, &now)
	if _, err := db.Write.Exec("UPDATE messages SET expires_at_ms=1 WHERE id='message-busy'"); err != nil {
		t.Fatal(err)
	}
	tx, err := db.Write.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT id FROM deliveries WHERE id='busy' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 1 {
		t.Fatalf("expire unlocked: n=%d err=%v", n, err)
	}
	assertDeliveryStatus(t, db.Read, "busy", "pending")
	assertDeliveryStatus(t, db.Read, "free", "cancelled")
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 1 {
		t.Fatalf("expire remaining: n=%d err=%v", n, err)
	}
	assertPendingCounter(t, db, 0)
}

func TestPostgresExpiryRollsBackWhenSharedMessageIsBusy(t *testing.T) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		t.Skip("requires PostgreSQL")
	}
	db := openTestDatabase(t)
	now := time.Now()
	for _, id := range []string{"a", "b"} {
		seedQueueDelivery(t, db, id, id, "normal", true, 3, now)
	}
	if _, err := db.Write.Exec(`UPDATE deliveries SET message_id='message-a' WHERE id='b';
		 UPDATE messages SET expires_at_ms=1 WHERE id='message-a'`); err != nil {
		t.Fatal(err)
	}
	// 允许过期清理先改两条投递，在汇总同一条消息时等锁超时。投递和计数必须一起回滚。
	tx, err := db.Write.BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	if _, err := tx.Exec("SELECT id FROM messages WHERE id='message-a' FOR UPDATE"); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	n, err := store.ExpirePendingBatch(ctx, now)
	var pgErr *pgconn.PgError
	if n != 0 || !errors.As(err, &pgErr) || pgErr.Code != "55P03" {
		t.Fatalf("expected lock timeout, n=%d err=%v", n, err)
	}
	assertPendingCounter(t, db, 2)
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 2 {
		t.Fatalf("expire both deliveries: n=%d err=%v", n, err)
	}
	assertPendingCounter(t, db, 0)
	var state string
	if err := db.Read.QueryRow("SELECT status FROM messages WHERE id='message-a'").Scan(&state); err != nil || state != "cancelled" {
		t.Fatal(state, err)
	}
}
