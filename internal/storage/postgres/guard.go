package postgres

import (
	"context"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
)

// Guard 用独立会话持有主服务锁。文件锁无法阻止另一台机器使用同一套数据库。
// 不占用业务连接池，业务池大小设为 1 时也能启动。会话丢失后停止主服务。
func Guard(parent context.Context, opts config.Database) (context.Context, func(), error) {
	pool, err := Connect(parent, opts, false)
	if err != nil {
		return nil, nil, err
	}
	conn, err := pool.Conn(parent)
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	closeConn := func() { conn.Close(); pool.Close() }
	var ok bool
	if err = conn.QueryRowContext(parent, "SELECT pg_try_advisory_lock(1744830021,2)").Scan(&ok); err != nil || !ok {
		closeConn()
		if err != nil {
			return nil, nil, err
		}
		return nil, nil, errors.New("another master or upgrade is using this PostgreSQL database")
	}
	ctx, cancel := context.WithCancelCause(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(5 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				ping, stop := context.WithTimeout(ctx, 5*time.Second)
				err := conn.PingContext(ping)
				stop()
				if err != nil {
					cancel(errors.New("PostgreSQL master lock connection lost"))
					return
				}
			}
		}
	}()
	release := func() { cancel(nil); <-done; closeConn() }
	return ctx, release, nil
}
