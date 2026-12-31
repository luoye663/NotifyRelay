package update

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

// 使用真实客户端和临时数据库验证：升级前停止写入，失败后只能恢复属于本次试运行的归档。
func TestPostgresUpgradeRecovery(t *testing.T) {
	if os.Getenv("NOTIFYRELAY_TEST_POSTGRES") == "" {
		t.Skip("requires PostgreSQL")
	}
	ctx := t.Context()
	opts := testdb.Options(t)
	dir := t.TempDir()
	l := launcher{dir: dir, root: filepath.Join(dir, "updates"), database: opts}
	if err := mkdir(l.root); err != nil {
		t.Fatal(err)
	}
	db, err := storage.OpenWith(ctx, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Write.ExecContext(ctx, `INSERT INTO messages(id,request_id,content,scheduled_at_ms,created_at_ms,updated_at_ms)
        VALUES('m','req','backup',1,1,1);
        INSERT INTO channels(id,name,provider_type,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('ch','test','fake',1,1,1,1);
        INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
        VALUES('d','m','ch','test','fake',1,'{}','h',3,1,1,1)`); err != nil {
		t.Fatal(err)
	}
	j := journal{Active: "v1.0.0", Trial: "v1.1.0", Backup: "notifyrelay-20261201T000000.dump"}
	path := l.backupPath(j)
	if err = maintenance.CreateFile(ctx, db, path); err != nil {
		t.Fatal(err)
	}
	if err = maintenance.Verify(ctx, path); err != nil {
		t.Fatal(err)
	}
	if err = maintenance.CreateFile(ctx, db, path); err == nil {
		t.Fatal("overwrote an existing backup")
	}
	if err = os.Symlink(path, path+".link.dump"); err != nil {
		t.Fatal(err)
	}
	if err = maintenance.Verify(ctx, path+".link.dump"); err == nil {
		t.Fatal("followed a backup symlink")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	a, err := postgres.ReadManifest(path)
	if err != nil {
		t.Fatal(err)
	}
	trial := postgres.NewTrial(opts, a)
	j.Postgres = &trial
	if err = save(l.root, "state.json", j); err != nil {
		t.Fatal(err)
	}
	// 迁移尚未提交时无需恢复，连备份文件也无需读取。
	if err = trial.Recover(ctx, opts, path+".unavailable"); err != nil {
		t.Fatal(err)
	}
	db, err = storage.OpenTrial(ctx, dir, opts, &trial)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Write.ExecContext(ctx, `DELETE FROM messages WHERE id='m'`); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	wrong := trial
	wrong.Instance = "other"
	if err = wrong.Recover(ctx, opts, path); err == nil {
		t.Fatal("restored to an unrelated installation")
	}
	wrong = trial
	wrong.SHA256 = "0000000000000000000000000000000000000000000000000000000000000000"
	if err = wrong.Recover(ctx, opts, path); err == nil {
		t.Fatal("unexpected backup accepted")
	}
	_, release, err := postgres.Guard(ctx, opts)
	if err != nil {
		t.Fatal(err)
	}
	if err = trial.Recover(ctx, opts, path); err == nil {
		t.Fatal("recovery overlapped a running master")
	}
	release()

	j, err = load(l.root)
	if err != nil {
		t.Fatal(err)
	}
	if err = l.rollback(ctx, j); err != nil {
		t.Fatal(err)
	}
	state, err := load(l.root)
	if err != nil || state.Trial != "" || state.Result != "rolled_back" || state.Active != j.Active {
		t.Fatalf("launcher state: %#v %v", state, err)
	}
	// 模拟恢复事务已经提交，但更新本地日志前断电。重试不能再次替换数据库。
	if err = trial.Recover(ctx, opts, path+".missing"); err != nil {
		t.Fatal(err)
	}
	// 第二次试运行在隔离失败版本后断电。普通启动不得初始化空库，原启动器必须能续做恢复。
	interrupted := postgres.NewTrial(opts, a)
	db, err = storage.OpenTrial(ctx, dir, opts, &interrupted)
	if err != nil {
		t.Fatal(err)
	}
	var isolated bool
	if err = db.Read.QueryRowContext(ctx, `SELECT nspowner=current_user::regrole
		OR NOT has_schema_privilege(oid,'USAGE') FROM pg_namespace WHERE nspname=?`,
		"notifyrelay_failed_"+trial.Token).Scan(&isolated); err != nil || !isolated {
		t.Fatalf("failed schema accessible to runtime role: %v", err)
	}
	if err = db.Migrate(ctx); err == nil {
		t.Fatal("normal startup accepted a pending trial")
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	owner, err := postgres.Connect(ctx, opts, true)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	if _, err = owner.ExecContext(ctx, "ALTER SCHEMA notifyrelay RENAME TO notifyrelay_failed_"+interrupted.Token); err != nil {
		t.Fatal(err)
	}
	if empty, err := storage.OpenWith(ctx, dir, opts); err == nil {
		empty.Close()
		t.Fatal("initialized empty database during recovery")
	}
	if err = interrupted.Recover(ctx, opts, path); err != nil {
		t.Fatal(err)
	}
	db, err = storage.ConnectWith(ctx, dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var body string
	if err = db.Read.QueryRowContext(ctx, `SELECT content FROM messages WHERE id='m'`).Scan(&body); err != nil || body != "backup" {
		t.Fatalf("restore %q: %v", body, err)
	}
	if _, err = db.Check(ctx, true); err != nil {
		t.Fatal(err)
	}
	// 新版已提交数据库，但本地日志仍显示试运行。启动器应补写成功状态并保留新版数据。
	committed := postgres.NewTrial(opts, a)
	j.Postgres = &committed
	next, err := storage.OpenTrial(ctx, dir, opts, &committed)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if err = committed.Commit(ctx, opts); err != nil {
		t.Fatal(err)
	}
	if _, err = next.Write.ExecContext(ctx, "UPDATE messages SET content='new' WHERE id='m'"); err != nil {
		t.Fatal(err)
	}
	if err = l.rollback(ctx, j); err != nil {
		t.Fatal(err)
	}
	state, err = load(l.root)
	if err != nil || state.Trial != "" || state.Result != "success" || state.Active != j.Trial || state.Previous != j.Active {
		t.Fatalf("committed state: %#v %v", state, err)
	}
	if err = trial.Recover(ctx, opts, path); err == nil {
		t.Fatal("stale rollback accepted after opening for business")
	}
	if err = next.Read.QueryRowContext(ctx, "SELECT content FROM messages WHERE id='m'").Scan(&body); err != nil || body != "new" {
		t.Fatalf("lost new data %q: %v", body, err)
	}
}
