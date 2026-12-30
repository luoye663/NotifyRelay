// Package testdb 供核心集成测试共用。PostgreSQL 测试只在本次创建的临时数据库中运行。
package testdb

import (
	"context"
	"crypto/rand"
	"database/sql"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

// PoolProbe 在基准计时前采样，计时后报告本轮总数。等待耗时按所有请求累加，
// 并发等待时可能超过整轮墙钟时间。单独统计超出空闲上限关闭的连接。
func PoolProbe(b *testing.B, db *sql.DB) func() {
	start := db.Stats()
	return func() {
		end := db.Stats()
		b.ReportMetric(float64(end.MaxIdleClosed-start.MaxIdleClosed), "pool-idle-closed")
		b.ReportMetric(float64(end.WaitCount-start.WaitCount), "pool-waits")
		b.ReportMetric((end.WaitDuration-start.WaitDuration).Seconds()*1000, "pool-wait-ms")
	}
}

func Options(t testing.TB) config.Database {
	t.Helper()
	raw := os.Getenv("NOTIFYRELAY_TEST_POSTGRES")
	if raw == "" {
		return config.Database{Driver: config.SQLite}
	}
	load := func(main, owner string) config.Database {
		opts, err := config.LoadDatabase(func(name string) (string, bool) {
			switch name {
			case "APP_DB_DRIVER":
				return config.Postgres, true
			case "APP_DATABASE_URL":
				return main, true
			case "APP_DATABASE_MAINTENANCE_URL":
				return owner, owner != ""
			}
			return "", false
		})
		if err != nil {
			t.Fatal(err)
		}
		return opts
	}
	opts := load(raw, os.Getenv("NOTIFYRELAY_TEST_OWNER"))
	admin := os.Getenv("NOTIFYRELAY_TEST_ADMIN")
	if admin == "" {
		admin = opts.AdminURL()
	}
	db, err := postgres.Connect(t.Context(), load(admin, ""), true)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	owner, _ := url.Parse(opts.AdminURL())
	name := "notifyrelay_test_" + strings.ToLower(rand.Text())
	id := pgx.Identifier{name}.Sanitize()
	if _, err = db.ExecContext(t.Context(), "CREATE DATABASE "+id+" OWNER "+pgx.Identifier{owner.User.Username()}.Sanitize()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		if _, err := db.ExecContext(ctx, "DROP DATABASE "+id); err != nil {
			t.Errorf("cleanup isolated database: %v", err)
		}
	})
	replaceDB := func(raw string) string {
		u, _ := url.Parse(raw)
		u.Path, u.RawPath = "/"+name, ""
		return u.String()
	}
	opts.URL, opts.MaintenanceURL = replaceDB(opts.URL), replaceDB(opts.AdminURL())
	return opts
}
