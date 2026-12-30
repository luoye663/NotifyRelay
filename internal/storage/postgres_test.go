package storage

import (
	"fmt"
	"os"
	"testing"
	"testing/fstest"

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
