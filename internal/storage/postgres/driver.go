// Package postgres 提供 PostgreSQL 连接、参数绑定和运维能力。
package postgres

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/luoye663/NotifyRelay/internal/config"
)

const Schema = "notifyrelay"

// 业务连接和维护连接都使用固定搜索路径，避免解析到 public 下的同名对象。
func Connect(ctx context.Context, opts config.Database, admin bool) (*sql.DB, error) {
	raw := opts.URL
	if admin {
		raw = opts.AdminURL()
	}
	cfg, err := pgx.ParseConfig(raw)
	if err != nil || len(cfg.Fallbacks) > 0 {
		return nil, errors.New("invalid PostgreSQL connection configuration")
	}
	cfg.RuntimeParams = map[string]string{
		"search_path":                         Schema,
		"application_name":                    "notifyrelay",
		"lock_timeout":                        "5s",
		"idle_in_transaction_session_timeout": "60s",
	}
	if !admin {
		cfg.RuntimeParams["statement_timeout"] = "30s"
	}
	if cfg.ConnectTimeout == 0 {
		cfg.ConnectTimeout = 5 * time.Second
	}
	db := sql.OpenDB(connector{stdlib.GetConnector(*cfg, stdlib.OptionAfterConnect(configureArrayEncoding))})
	db.SetMaxOpenConns(opts.MaxOpen)
	db.SetMaxIdleConns(opts.MaxIdle)
	db.SetConnMaxIdleTime(5 * time.Minute)
	db.SetConnMaxLifetime(time.Hour)
	var version int
	if err := db.QueryRowContext(ctx, "SHOW server_version_num").Scan(&version); err != nil {
		db.Close()
		// 驱动错误可能含 URL、用户名和服务端细节，不原样返回。
		return nil, errors.New("PostgreSQL connection failed, check endpoint, TLS and credentials")
	}
	if version < 160000 {
		db.Close()
		return nil, errors.New("PostgreSQL 16 or newer required")
	}
	return db, nil
}

// 在驱动边界统一处理 DB、Tx 和预编译语句。仅转换程序定义的 SQL，不接触参数值。
type connector struct{ driver.Connector }
type conn struct{ *stdlib.Conn }

func (c connector) Connect(ctx context.Context) (driver.Conn, error) {
	raw, err := c.Connector.Connect(ctx)
	if err != nil {
		return nil, errors.New("PostgreSQL connection failed")
	}
	return &conn{raw.(*stdlib.Conn)}, nil
}

func (c *conn) Prepare(query string) (driver.Stmt, error) {
	return c.Conn.Prepare(Bind(query))
}
func (c *conn) PrepareContext(ctx context.Context, query string) (driver.Stmt, error) {
	return c.Conn.PrepareContext(ctx, Bind(query))
}
func (c *conn) ExecContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Result, error) {
	if len(args) > 0 {
		query = Bind(query)
	}
	return c.Conn.ExecContext(ctx, query, args)
}
func (c *conn) QueryContext(ctx context.Context, query string, args []driver.NamedValue) (driver.Rows, error) {
	if len(args) > 0 {
		query = Bind(query)
	}
	return c.Conn.QueryContext(ctx, query, args)
}

// WithConn 在现有业务连接池中借用一条连接。pgx 连接只在回调期间有效，
// 批处理及其事务必须在返回连接池前结束。
func WithConn(ctx context.Context, pool *sql.DB, fn func(*pgx.Conn) error) error {
	c, err := pool.Conn(ctx)
	if err != nil {
		return err
	}
	defer c.Close()
	return c.Raw(func(raw any) error {
		driverConn, ok := raw.(*conn)
		if !ok {
			return errors.New("expected PostgreSQL driver connection")
		}
		return fn(driverConn.Conn.Conn())
	})
}

// Bind 把共享语句的 ? 或 ?1 等编号参数转为 pgx 参数。引号和注释里的问号属于 SQL 本身，
// PostgreSQL JSON 运算符写作 ??。迁移文件使用原生 SQL，不走此转换。
func Bind(query string) string {
	count := strings.Count(query, "?")
	if count == 0 {
		return query
	}
	// 队列满批会有数百个参数。提前为编号留出空间，复用数字缓冲区。
	var out strings.Builder
	out.Grow(len(query) + 3*count)
	var digits [20]byte
	next, start := 1, 0
	for i := 0; i < len(query); {
		switch query[i] {
		case 39, '"':
			quote := query[i]
			i++
			for i < len(query) {
				if query[i] == quote {
					i++
					if i == len(query) || query[i] != quote {
						break
					}
				}
				i++
			}
		case '-':
			if strings.HasPrefix(query[i:], "--") {
				for i < len(query) && query[i] != '\n' {
					i++
				}
			} else {
				i++
			}
		case '/':
			if strings.HasPrefix(query[i:], "/*") {
				end := strings.Index(query[i+2:], "*/")
				if end < 0 {
					i = len(query)
				} else {
					i += end + 4
				}
			} else {
				i++
			}
		case '?':
			out.WriteString(query[start:i])
			i++
			if i < len(query) && query[i] == '?' {
				out.WriteByte('?')
				i++
			} else {
				out.WriteByte('$')
				num := i
				for i < len(query) && query[i] >= '0' && query[i] <= '9' {
					i++
				}
				if num == i {
					out.Write(strconv.AppendInt(digits[:0], int64(next), 10))
					next++
				} else {
					out.WriteString(query[num:i])
					n, _ := strconv.Atoi(query[num:i])
					next = max(next, n+1)
				}
			}
			start = i
		default:
			i++
		}
	}
	out.WriteString(query[start:])
	return out.String()
}
