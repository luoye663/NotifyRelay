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

// 入队和重放会将有待投递任务的消息置为 routed。条件与 PostgreSQL 的
// idx_messages_expires 一致，保留 accepted 以覆盖尚未更新状态的消息。
const pgExpiringMessages = `(SELECT id,expires_at_ms FROM messages
    WHERE expires_at_ms IS NOT NULL AND status IN ('accepted','routed')) m`

func (d *Database) expiryJoin() string {
	if d.Postgres() {
		return pgExpiringMessages + " JOIN deliveries d ON d.message_id=m.id"
	}
	// SQLite 需要从过期时间的部分索引出发，避免每次调度扫描整个通道。
	return "messages m INDEXED BY idx_messages_expires CROSS JOIN deliveries d ON d.message_id=m.id"
}

func (d *Database) leaseToken() string {
	if d.Postgres() {
		return "replace(gen_random_uuid()::text,'-','')"
	}
	return "lower(hex(randomblob(16)))"
}

// LockedIDs 只接受固定模板生成的单表 ID 查询。每批只选取未被其他事务占用的记录。
func (d *Database) LockedIDs(query string) string {
	return d.lockedIDs(query, " FOR UPDATE SKIP LOCKED")
}

// 必须只执行一次带 LIMIT 的加锁子查询，否则并发跳过已锁行时可能超出本批上限。
func (d *Database) lockedIDs(query, lock string) string {
	if !d.Postgres() {
		return query
	}
	return "WITH candidates AS MATERIALIZED (" + query + lock + ") SELECT id FROM candidates"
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
