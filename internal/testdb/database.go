// Package testdb 供核心集成测试共用。PostgreSQL 测试只在本次创建的临时数据库中运行。
package testdb

import (
	"context"
	"crypto/rand"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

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
