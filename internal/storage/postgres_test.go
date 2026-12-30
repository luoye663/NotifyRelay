package storage

import (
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
	if err := db.Read.QueryRowContext(ctx, "SELECT instance_id::text,generation FROM installation WHERE id=1").Scan(&before.Instance, &before.Generation); err != nil {
		t.Fatal(err)
	}
	before.Version = 1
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
	files := fstest.MapFS{
		"0001_initial.sql": {},
		"0002_next.sql":    {Data: []byte("CREATE TABLE added(id int)")},
		"0003_failed.sql":  {Data: []byte("SELECT 1/0")},
	}
	if err := db.migratePostgres(ctx, files, &trial); err == nil {
		t.Fatal("invalid migration succeeded")
	}
	var unchanged bool
	if err := db.Read.QueryRowContext(ctx, `SELECT generation=? AND to_regclass('notifyrelay.added') IS NULL AND
        (SELECT max(version) FROM schema_migrations)=1 FROM installation`, before.Generation).Scan(&unchanged); err != nil || !unchanged {
		t.Fatalf("rollback = %v %v", unchanged, err)
	}
	delete(files, "0003_failed.sql")
	if err := db.migratePostgres(ctx, files, &trial); err != nil {
		t.Fatal(err)
	}
	if err := db.Migrate(ctx); err == nil {
		t.Fatal("older version silently accepted an unknown migration")
	}
}
