package storage

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
)

// 以下片段只由固定的查询模板调用，业务输入一律通过参数传入。
func (d *Database) index(name string) string {
	if d.Postgres() {
		return ""
	}
	return " INDEXED BY " + name
}

func (d *Database) leaseToken() string {
	if d.Postgres() {
		return "replace(gen_random_uuid()::text,'-','')"
	}
	return "lower(hex(randomblob(16)))"
}

// LockedIDs 只接受固定模板生成的单表 ID 查询。每批只选取未被其他事务占用的记录。
func (d *Database) LockedIDs(query string) string {
	// 必须只执行一次带 LIMIT 的加锁子查询，否则并发跳过已锁行时可能超出本批上限。
	if !d.Postgres() {
		return query
	}
	return "WITH candidates AS MATERIALIZED (" + query + " FOR UPDATE SKIP LOCKED) SELECT id FROM candidates"
}

func (d *Database) skipDeliveries() string {
	if d.Postgres() {
		return " FOR UPDATE OF d SKIP LOCKED"
	}
	return ""
}

func (d *Database) forUpdate() string {
	if d.Postgres() {
		return " FOR UPDATE"
	}
	return ""
}

func (d *Database) forShare() string {
	if d.Postgres() {
		return " FOR SHARE"
	}
	return ""
}

// JSONEach 展开字符串数组，两种数据库均返回 value 列。
func (d *Database) JSONEach() string {
	if d.Postgres() {
		return "json_array_elements_text"
	}
	return "json_each"
}

// ChannelQueueCounts 返回按通道汇总的待领和重试数。PostgreSQL 在投递事务里
// 维护计数，SQLite 沿活跃索引分组，排除仍持有租约的在途任务。
func (d *Database) ChannelQueueCounts() string {
	if d.Postgres() {
		return "channel_queue_counts"
	}
	return `(SELECT channel_id,count(*) AS pending_retry_count
	    FROM deliveries INDEXED BY idx_deliveries_channel_due
	    WHERE status IN ('pending','retry','processing') AND status<>'processing'
	    GROUP BY channel_id)`
}

func AuditID() string {
	var b [16]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

type writeScope int

const (
	setupScope writeScope = iota + 1
	routeScope
	ingestScope
	settingsScope
)

// RoutingConfigTx 将路由依赖的校验和变更串行化。节点组引用保存在 JSON 中，
// 没有外键能阻止校验后并发删除节点组。只有管理操作使用此锁，投递和接入不受影响。
func (d *Database) RoutingConfigTx(ctx context.Context, fn func(*sql.Tx) error) error {
	return d.scopedTx(ctx, routeScope, fn)
}

// 跨行约束（如首次创建管理员和路由版本）无法只锁定已有行，空表也需要互斥。
// SQLite 的写事务已是 IMMEDIATE，PostgreSQL 仅串行化相同业务范围内的写入。
func (d *Database) scopedTx(ctx context.Context, scope writeScope, fn func(*sql.Tx) error) error {
	return WithTx(ctx, d.Write, func(tx *sql.Tx) error {
		if d.Postgres() {
			if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(1744830022, ?)", int(scope)); err != nil {
				return err
			}
		}
		return fn(tx)
	})
}
