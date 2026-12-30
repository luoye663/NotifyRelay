package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage/postgres"
)

// Batch 先按投递 ID 顺序锁定并校验整批死信，只读取状态、消息和通道，
// 不读取尝试历史或把待重放的载荷传到 Go。提交后才允许唤醒相关通道。
func (s QueueStore) Batch(ctx context.Context, ids []string, replay bool, actor queue.Actor, now time.Time, newID func() (string, error)) (queue.BatchResult, error) {
	if len(ids) == 0 || len(ids) > queue.MaxDeadLetterBatch {
		return queue.BatchResult{}, queue.ErrInvalid
	}
	args := make([]any, len(ids))
	for i := range ids {
		args[i] = ids[i]
	}
	lock := s.DB.forUpdate()
	if replay {
		lock = s.DB.forShare()
	}
	check := `SELECT id,status,message_id,channel_id FROM deliveries WHERE id IN (` + valueRows("?", len(ids)) + `) ORDER BY id` + lock
	var result queue.BatchResult
	var writes []queueStatement
	prepare := func(rows queueRows) error {
		messages, channels, err := readDeadLetters(rows, ids)
		if err != nil {
			return err
		}
		ms := millis(now)
		result.Created = []string{}
		if replay {
			slices.Sort(channels)
			result.Channels = slices.Compact(channels)
			result.Created = make([]string, len(ids))
			for i := range ids {
				value, err := newID()
				if err != nil {
					return err
				}
				result.Created[i] = value
			}
			writes = append(writes, s.replayInsert(ids, result.Created, ms))
		} else {
			writes = cancelWrites(args, ms)
		}
		audit, err := deadLetterAudit(actor, ids, result.Created, ms)
		if err != nil {
			return err
		}
		writes = append(writes, audit)
		if s.DB.Postgres() {
			writes = appendPGMessageWrites(writes, messages, ms)
		} else {
			// 旧投递与新投递属于同一消息，使用旧 ID 即可覆盖取消和重放两种情况。
			writes = append(writes, queueStatement{query: s.DB.reconcileSQL(len(ids)), args: append([]any{ms}, args...)})
		}
		return nil
	}

	var err error
	if s.DB.Postgres() {
		var first pgx.Batch
		first.BeginTx(pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
		first.Queue(postgres.Bind(check), args...).Query(func(rows pgx.Rows) error { return prepare(rows) })
		err = s.postgresQueueTx(ctx, &first, func(tx pgx.Tx) error {
			var second pgx.Batch
			appendPGQueueWrites(&second, writes, len(ids))
			return tx.SendBatch(ctx, &second).Close()
		})
	} else {
		err = WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
			rows, err := tx.QueryContext(ctx, check, args...)
			if err != nil {
				return err
			}
			defer rows.Close()
			if err := prepare(rows); err != nil {
				return err
			}
			return execQueueWrites(ctx, tx, writes, len(ids))
		})
	}
	if err != nil {
		return queue.BatchResult{}, err
	}
	return result, nil
}

// 锁按数据库顺序获取，状态按请求顺序检查。重放时同一个原 ID 可以
// 对应多个新 ID。重复取消会因更新行数不足而整批回滚。
func readDeadLetters(rows queueRows, ids []string) (messages, channels []string, err error) {
	dead := make(map[string]bool, len(ids))
	messages, channels = make([]string, 0, len(ids)), make([]string, 0, len(ids))
	var id, status, message, channel string
	for rows.Next() {
		if err := rows.Scan(&id, &status, &message, &channel); err != nil {
			return nil, nil, err
		}
		dead[id] = status == "dead"
		messages = append(messages, message)
		channels = append(channels, channel)
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
		ok, exists := dead[id]
		if !exists {
			return nil, nil, queue.ErrNotFound
		}
		if !ok {
			return nil, nil, queue.ErrConflict
		}
	}
	return messages, channels, nil
}

func (s QueueStore) replayInsert(ids, created []string, ms int64) queueStatement {
	args := make([]any, 0, len(ids)*2+3)
	for i, id := range ids {
		args = append(args, id, created[i])
	}
	// 重放沿用原载荷、模板和设备绑定，采用当前通道配置和当前重试策略。
	query := `WITH replay(old_id,new_id) AS (VALUES ` + valueRows("(?,?)", len(ids)) + `)
	INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,replay_of_delivery_id,channel_name_snapshot,
	  provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,
	  payload_hash,dedup_key,attempt_count,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id)
	SELECT r.new_id,d.message_id,d.channel_id,d.template_id,d.kind,d.id,c.name,c.provider_type,c.config_version,
	  d.template_version,'pending',d.priority,d.rendered_payload_json,d.payload_hash,d.dedup_key,0,c.max_attempts,?,?,?,rp.id
	FROM replay r JOIN deliveries d ON d.id=r.old_id JOIN channels c ON c.id=d.channel_id CROSS JOIN retry_policies rp
	WHERE d.status='dead' AND c.archived_at_ms IS NULL AND rp.active=1` + s.DB.forShare()
	return queueStatement{query: query, args: append(args, ms, ms, ms), missing: queue.ErrConflict}
}

func cancelWrites(ids []any, ms int64) []queueStatement {
	in := ` IN (` + valueRows("?", len(ids)) + `)`
	args := append([]any{ms, ms}, ids...)
	return []queueStatement{
		{query: `UPDATE deliveries SET status='cancelled',completed_at_ms=?,lease_owner=NULL,lease_token=NULL,
		  lease_until_ms=NULL,last_error_code='CANCELLED_BY_ADMIN',last_error_message='cancelled by administrator',
		  updated_at_ms=? WHERE id` + in + ` AND status IN ('pending','retry','processing','dead')`, args: args, missing: queue.ErrConflict},
		{query: `UPDATE delivery_attempts SET finished_at_ms=?,duration_ms=?-started_at_ms,outcome='cancelled',
		  retryable=0,provider_code='CANCELLED_BY_ADMIN',error_message='cancelled by administrator'
		  WHERE delivery_id` + in + ` AND outcome='running'`, args: args},
	}
}

// 逐条审计和批次审计一起写入。任何投递未能更新，审计也随事务回滚。
func deadLetterAudit(actor queue.Actor, ids, created []string, ms int64) (queueStatement, error) {
	action := "dead_letter.cancel_batch"
	if len(created) > 0 {
		action = "dead_letter.replay_batch"
	}
	items := make([]queueAudit, 0, len(ids)+1)
	for i, id := range ids {
		item := queueAudit{action: "delivery.cancel", id: id}
		if len(created) > 0 {
			item.action = "delivery.replay"
			item.summary = struct {
				NewID string `json:"new_delivery_id"`
			}{created[i]}
		}
		items = append(items, item)
	}
	items = append(items, queueAudit{action: action, summary: map[string]any{"delivery_ids": ids, "created_ids": created}})
	return auditWrite(actor, items, ms)
}

type queueAudit struct {
	action, id string
	summary    any
}

func auditWrite(actor queue.Actor, items []queueAudit, ms int64) (queueStatement, error) {
	// 操作者、来源和时间对整批相同，只绑定一次。单条和批量共用审计字段。
	const insert = `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms)
	SELECT id,'admin',?,action,'delivery',resource_id,?,?,summary_json,? FROM entries`
	args := make([]any, 0, 4*len(items)+4)
	for _, item := range items {
		summary := "{}"
		if item.summary != nil {
			raw, err := json.Marshal(item.summary)
			if err != nil {
				return queueStatement{}, err
			}
			summary = string(raw)
		}
		args = append(args, AuditID(), item.action, nullString(item.id), summary)
	}
	args = append(args, nullString(actor.ID), nullString(actor.RequestID), nullString(actor.IPAddress), ms)
	query := `WITH entries(id,action,resource_id,summary_json) AS (VALUES ` + valueRows("(?,?,?,?)", len(items)) + `) ` + insert
	return queueStatement{query: query, args: args}, nil
}
