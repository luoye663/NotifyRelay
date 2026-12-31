package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
)

type ChannelStore struct{ DB *Database }

// 编排只需要通道标识与状态。保留归档项以展示已有绑定，避免读取配置和密钥。
func (s ChannelStore) ListSummaries(ctx context.Context) ([]channels.Summary, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT c.id,coalesce(a.short_id,''),c.name,c.provider_type,c.enabled,c.archived_at_ms
		FROM channels c LEFT JOIN channel_short_ids a ON a.channel_id=c.id AND a.active=1
		ORDER BY c.created_at_ms DESC,c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []channels.Summary{}
	for rows.Next() {
		var item channels.Summary
		var archived sql.NullInt64
		if err := rows.Scan(&item.ID, &item.ShortID, &item.Name, &item.ProviderType, &item.Enabled, &archived); err != nil {
			return nil, err
		}
		item.ArchivedAt = timePtr(archived)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s ChannelStore) List(ctx context.Context) ([]channels.Channel, error) {
	rows, err := s.DB.Read.QueryContext(ctx, channelSelect+` ORDER BY c.created_at_ms DESC,c.id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []channels.Channel{}
	for rows.Next() {
		item, scanErr := scanChannel(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s ChannelStore) Get(ctx context.Context, id string) (channels.Channel, error) {
	item, err := scanChannel(s.DB.Read.QueryRowContext(ctx, channelSelect+` WHERE c.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return channels.Channel{}, channels.ErrNotFound
	}
	return item, err
}

func (s ChannelStore) Create(ctx context.Context, item channels.Channel, audit channels.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		// 系统 ID 也不能与任何已保留的短 ID 重名。
		var taken bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channel_short_ids WHERE short_id=?)`, item.ID).Scan(&taken); err != nil {
			return err
		}
		if taken {
			return channels.ErrShortIDTaken
		}
		groups, err := s.checkAgentGroups(ctx, tx, item)
		if err != nil {
			return err
		}
		config, err := json.Marshal(item.Config)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO channels(agent_groups,id,name,provider_type,provider_schema_ver,enabled,config_json,config_version,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,health_status,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, groups, item.ID, item.Name, item.ProviderType, item.ProviderSchemaVersion, boolInt(item.Enabled), string(config), item.ConfigVersion, item.RatePerSecond, item.Burst, item.MaxConcurrency, item.TimeoutMS, item.MaxAttempts, item.Health.Status, millis(item.CreatedAt), millis(item.UpdatedAt))
		if err != nil {
			return err
		}
		if item.ShortID != "" {
			if err := setChannelShortID(ctx, tx, item); err != nil {
				return err
			}
		}
		if err := writeChannelSecret(ctx, tx, item); err != nil {
			return err
		}
		return insertChannelAudit(ctx, tx, audit)
	})
}

func (s ChannelStore) Update(ctx context.Context, item channels.Channel, configChanged, shortIDChanged bool, audit channels.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		groups, err := s.checkAgentGroups(ctx, tx, item)
		if err != nil {
			return err
		}
		config, err := json.Marshal(item.Config)
		if err != nil {
			return err
		}
		// 并发保存不得把旧密文挂到同一个配置版本上。
		expected := item.ConfigVersion
		if configChanged {
			expected--
		}
		result, err := tx.ExecContext(ctx, `UPDATE channels SET agent_groups=?,name=?,config_json=?,config_version=?,rate_per_second=?,burst=?,max_concurrency=?,timeout_ms=?,max_attempts=?,health_status=?,consecutive_failures=?,blocked_until_ms=?,updated_at_ms=? WHERE id=? AND config_version=? AND archived_at_ms IS NULL`, groups, item.Name, string(config), item.ConfigVersion, item.RatePerSecond, item.Burst, item.MaxConcurrency, item.TimeoutMS, item.MaxAttempts, item.Health.Status, item.Health.ConsecutiveFailures, nullableMillis(item.Health.BlockedUntil), millis(item.UpdatedAt), item.ID, expected)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return channels.ErrVersionConflict
		}
		if shortIDChanged {
			if err := setChannelShortID(ctx, tx, item); err != nil {
				return err
			}
		}
		if configChanged {
			if _, err := tx.ExecContext(ctx, `DELETE FROM channel_secrets WHERE channel_id=?`, item.ID); err != nil {
				return err
			}
			if err := writeChannelSecret(ctx, tx, item); err != nil {
				return err
			}
		}
		return insertChannelAudit(ctx, tx, audit)
	})
}

// 只允许原通道恢复历史短 ID。占用失败时由外层事务一起回滚旧 ID 的停用和通道更新。
func setChannelShortID(ctx context.Context, tx *sql.Tx, item channels.Channel) error {
	if _, err := tx.ExecContext(ctx, `UPDATE channel_short_ids SET active=0 WHERE channel_id=? AND active=1`, item.ID); err != nil {
		return err
	}
	if item.ShortID == "" {
		return nil
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO channel_short_ids(short_id,channel_id,active)
        SELECT ?,?,1 WHERE NOT EXISTS(SELECT 1 FROM channels WHERE id=?)
        ON CONFLICT(short_id) DO UPDATE SET active=1 WHERE channel_short_ids.channel_id=excluded.channel_id`, item.ShortID, item.ID, item.ShortID)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil {
		return err
	} else if n == 0 {
		return channels.ErrShortIDTaken
	}
	return nil
}

func (s ChannelStore) SetEnabled(ctx context.Context, id string, enabled bool, now time.Time, audit channels.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE channels SET enabled=?,updated_at_ms=? WHERE id=? AND archived_at_ms IS NULL`, boolInt(enabled), millis(now), id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			var archived sql.NullInt64
			if scanErr := tx.QueryRowContext(ctx, `SELECT archived_at_ms FROM channels WHERE id=?`, id).Scan(&archived); errors.Is(scanErr, sql.ErrNoRows) {
				return channels.ErrNotFound
			}
			if archived.Valid {
				return channels.ErrArchived
			}
			return channels.ErrNotFound
		}
		// 先更新并锁定通道，再检查设备。若解绑事务已提交，整个启用操作一起回滚。
		if enabled {
			if err := requireDevice(ctx, tx, id); err != nil {
				return err
			}
		}
		return insertChannelAudit(ctx, tx, audit)
	})
}

func (s ChannelStore) QueueSummary(ctx context.Context, id string) (channels.QueueSummary, error) {
	var archived sql.NullInt64
	var result channels.QueueSummary
	// 在连接时只取活跃投递，命中通道调度索引。空通道也要保留，才能区分不存在与计数为零。
	err := s.DB.Read.QueryRowContext(ctx, `SELECT c.archived_at_ms,
		count(CASE WHEN d.kind<>'test' AND d.status IN ('pending','retry') THEN 1 END),
		count(CASE WHEN d.kind<>'test' AND d.status='processing' THEN 1 END),
		count(CASE WHEN d.kind='test' AND d.status IN ('pending','retry') THEN 1 END)
		FROM channels c LEFT JOIN deliveries d`+s.DB.index("idx_deliveries_channel_due")+` ON d.channel_id=c.id AND d.status IN ('pending','retry','processing')
		WHERE c.id=? GROUP BY c.id`, id).Scan(&archived, &result.PendingRetryCount, &result.ProcessingCount, &result.TestPendingCount)
	if errors.Is(err, sql.ErrNoRows) {
		return result, channels.ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if archived.Valid {
		return result, channels.ErrArchived
	}
	return result, nil
}

func (s ChannelStore) Disable(ctx context.Context, id, pendingPolicy string, revoke bool, now time.Time, audit channels.Audit) (channels.DisableResult, error) {
	result := channels.DisableResult{Updated: true, PendingPolicy: pendingPolicy}
	err := s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		updated, err := tx.ExecContext(ctx, `UPDATE channels SET enabled=0,updated_at_ms=? WHERE id=? AND archived_at_ms IS NULL`, millis(now), id)
		if err != nil {
			return err
		}
		if affected, _ := updated.RowsAffected(); affected == 0 {
			return channelStateError(ctx, tx, id)
		}
		if err := tx.QueryRowContext(ctx, `SELECT
			count(CASE WHEN status IN ('pending','retry') THEN 1 END),
			count(CASE WHEN status='processing' THEN 1 END)
			FROM deliveries`+s.DB.index("idx_deliveries_channel_due")+` WHERE channel_id=? AND kind<>'test' AND status IN ('pending','retry','processing')`, id).Scan(&result.RetainedCount, &result.ProcessingCount); err != nil {
			return err
		}
		// 撤销、停用、取消待发和审计必须在同一事务内完成，未绑定时回滚整个操作。
		if revoke {
			deleted, err := tx.ExecContext(ctx, "DELETE FROM push_devices WHERE channel_id=? AND paired_at_ms IS NOT NULL", id)
			if err != nil {
				return err
			}
			if n, _ := deleted.RowsAffected(); n != 1 {
				return channels.ErrUnpaired
			}
		} else if pendingPolicy == "cancel" {
			// 从当前设备的未确认收件箱开始，沿投递主键核对通道和类型，避免读取整条通道的历史。
			if _, err := tx.ExecContext(ctx, `UPDATE push_inbox SET cancelled=1
				WHERE device_id=(SELECT id FROM push_devices WHERE channel_id=?) AND cancelled=0 AND ack_ms IS NULL
				AND (SELECT d.kind FROM deliveries d WHERE d.id=push_inbox.delivery_id AND d.channel_id=?)<>'test'`, id, id); err != nil {
				return err
			}
		}
		if pendingPolicy == "cancel" && result.RetainedCount > 0 {
			result.CancelledCount, err = s.cancelPending(ctx, tx, id, now, "CHANNEL_DISABLED", "channel disabled by administrator")
			if err != nil {
				return err
			}
			result.RetainedCount = 0
		}
		audit.Summary["pending_policy"] = pendingPolicy
		audit.Summary["cancelled_count"] = result.CancelledCount
		audit.Summary["retained_count"] = result.RetainedCount
		audit.Summary["processing_count"] = result.ProcessingCount
		return insertChannelAudit(ctx, tx, audit)
	})
	return result, err
}

func channelStateError(ctx context.Context, tx *sql.Tx, id string) error {
	var archived sql.NullInt64
	if err := tx.QueryRowContext(ctx, `SELECT archived_at_ms FROM channels WHERE id=?`, id).Scan(&archived); errors.Is(err, sql.ErrNoRows) {
		return channels.ErrNotFound
	} else if err != nil {
		return err
	}
	if archived.Valid {
		return channels.ErrArchived
	}
	return channels.ErrNotFound
}

func (s ChannelStore) Archive(ctx context.Context, id string, now time.Time, audit channels.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE channels SET enabled=0,archived_at_ms=?,updated_at_ms=? WHERE id=? AND archived_at_ms IS NULL`, millis(now), millis(now), id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return channels.ErrNotFound
		}
		if _, err := tx.ExecContext(ctx, `UPDATE routing_rule_targets SET enabled=0,updated_at_ms=? WHERE channel_id=? AND enabled=1`, millis(now), id); err != nil {
			return err
		}
		n, err := s.cancelPending(ctx, tx, id, now, "CHANNEL_ARCHIVED", "channel archived by administrator")
		if err != nil {
			return err
		}
		audit.Summary["cancelled_count"] = n
		return insertChannelAudit(ctx, tx, audit)
	})
}

// 先读完 RETURNING 再复用事务连接。分批更新消息，避免大通道停用时逐条往返数据库。
func (s ChannelStore) cancelPending(ctx context.Context, tx *sql.Tx, channel string, now time.Time, code, message string) (int, error) {
	// 按活跃索引筛选，再排除已经发出的任务，保留在途租约。
	rows, err := tx.QueryContext(ctx, `UPDATE deliveries`+s.DB.index("idx_deliveries_channel_due")+`
		SET status='cancelled',completed_at_ms=?,last_error_code=?,last_error_message=?,updated_at_ms=?
		WHERE channel_id=? AND kind<>'test' AND status IN ('pending','retry','processing') AND status<>'processing'
		RETURNING id`, millis(now), code, message, millis(now), channel)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return 0, err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	for chunk := range slices.Chunk(ids, 256) {
		if err := s.DB.reconcileMessages(ctx, tx, chunk, millis(now)); err != nil {
			return 0, err
		}
	}
	return len(ids), nil
}

func (s ChannelStore) CreateTest(ctx context.Context, item channels.TestEntry, audit channels.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		var archived sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT archived_at_ms FROM channels WHERE id=?`+s.DB.forUpdate(), item.ChannelID).Scan(&archived); errors.Is(err, sql.ErrNoRows) {
			return channels.ErrNotFound
		} else if err != nil {
			return err
		} else if archived.Valid {
			return channels.ErrArchived
		}
		if item.ProviderType == "notifyrelay" {
			if err := requireDevice(ctx, tx, item.ChannelID); err != nil {
				return err
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO messages(id,request_id,source,title,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,'routed',?,?,?)`, item.MessageID, item.RequestID, "system:channel_test", "NotifyRelay test", "Channel test delivery", millis(item.CreatedAt), millis(item.CreatedAt), millis(item.CreatedAt))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id) VALUES(?,?,?,'test',?,?,?,'pending',?,?,?,?,?,?,(SELECT id FROM retry_policies WHERE active=1))`, item.DeliveryID, item.MessageID, item.ChannelID, item.ChannelName, item.ProviderType, item.ConfigVersion, item.PayloadJSON, item.PayloadHash, item.MaxAttempts, millis(item.CreatedAt), millis(item.CreatedAt), millis(item.CreatedAt))
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE channels SET last_test_at_ms=?,updated_at_ms=? WHERE id=?`, millis(item.CreatedAt), millis(item.CreatedAt), item.ChannelID); err != nil {
			return err
		}
		return insertChannelAudit(ctx, tx, audit)
	})
}

const channelSelect = `SELECT c.agent_groups,c.id,coalesce(a.short_id,''),c.name,c.provider_type,c.provider_schema_ver,c.enabled,c.config_json,c.config_version,c.rate_per_second,c.burst,c.max_concurrency,c.timeout_ms,c.max_attempts,c.health_status,c.consecutive_failures,c.blocked_until_ms,c.last_test_at_ms,c.last_success_at_ms,c.last_error_at_ms,coalesce(c.last_error_code,''),coalesce(c.last_error_message,''),c.created_at_ms,c.updated_at_ms,c.archived_at_ms,s.cipher_version,s.nonce,s.ciphertext,s.updated_at_ms FROM channels c LEFT JOIN channel_secrets s ON s.channel_id=c.id LEFT JOIN channel_short_ids a ON a.channel_id=c.id AND a.active=1`

func scanChannel(row scanner) (channels.Channel, error) {
	var item channels.Channel
	var config, groups string
	var enabled int
	var blocked, lastTest, lastSuccess, lastError, archived sql.NullInt64
	var cipherVersion, secretUpdated sql.NullInt64
	var nonce, ciphertext []byte
	var created, updated int64
	err := row.Scan(&groups, &item.ID, &item.ShortID, &item.Name, &item.ProviderType, &item.ProviderSchemaVersion, &enabled, &config, &item.ConfigVersion, &item.RatePerSecond, &item.Burst, &item.MaxConcurrency, &item.TimeoutMS, &item.MaxAttempts, &item.Health.Status, &item.Health.ConsecutiveFailures, &blocked, &lastTest, &lastSuccess, &lastError, &item.Health.LastErrorCode, &item.Health.LastErrorMessage, &created, &updated, &archived, &cipherVersion, &nonce, &ciphertext, &secretUpdated)
	if err != nil {
		return item, err
	}
	if err := json.Unmarshal([]byte(groups), &item.AgentGroups); err != nil {
		return item, err
	}
	if err := json.Unmarshal([]byte(config), &item.Config); err != nil {
		return item, err
	}
	item.Enabled, item.CreatedAt, item.UpdatedAt = enabled == 1, fromMillis(created), fromMillis(updated)
	item.ArchivedAt, item.Health.BlockedUntil, item.Health.LastTestAt, item.Health.LastSuccessAt, item.Health.LastErrorAt = timePtr(archived), timePtr(blocked), timePtr(lastTest), timePtr(lastSuccess), timePtr(lastError)
	if cipherVersion.Valid {
		item.Secret = &channels.EncryptedSecrets{Version: int(cipherVersion.Int64), Nonce: nonce, Ciphertext: ciphertext, UpdatedAt: fromMillis(secretUpdated.Int64)}
	}
	return item, nil
}
func writeChannelSecret(ctx context.Context, tx *sql.Tx, item channels.Channel) error {
	if item.Secret == nil {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT INTO channel_secrets(channel_id,cipher_version,nonce,ciphertext,updated_at_ms) VALUES(?,?,?,?,?)`, item.ID, item.Secret.Version, item.Secret.Nonce, item.Secret.Ciphertext, millis(item.Secret.UpdatedAt))
	return err
}
func insertChannelAudit(ctx context.Context, tx *sql.Tx, item channels.Audit) error {
	summary, err := json.Marshal(item.Summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,?,'channel',?,?,?,?,?)`, item.ID, nullString(item.ActorID), item.Action, nullString(item.ResourceID), nullString(item.RequestID), nullString(item.IPAddress), string(summary), millis(item.CreatedAt))
	return err
}

// 在写事务内确认绑定，防止启用或测试与管理员解绑并发。
func requireDevice(ctx context.Context, tx *sql.Tx, channel string) error {
	var missing bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels c WHERE c.id=? AND c.provider_type='notifyrelay' AND c.archived_at_ms IS NULL AND NOT EXISTS(SELECT 1 FROM push_devices WHERE channel_id=c.id AND paired_at_ms IS NOT NULL))`, channel).Scan(&missing)
	if err != nil {
		return err
	}
	if missing {
		return channels.ErrUnpaired
	}
	return nil
}

func (s ChannelStore) checkAgentGroups(ctx context.Context, tx *sql.Tx, item channels.Channel) (string, error) {
	if len(item.AgentGroups) == 0 || len(item.AgentGroups) > 64 || (item.ProviderType != "notifyrelay" && len(item.AgentGroups) != 1) {
		return "", channels.ErrInvalid
	}
	raw, err := json.Marshal(item.AgentGroups)
	if err != nil {
		return "", err
	}
	var count int
	if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM agent_groups WHERE id IN (SELECT value FROM `+s.DB.JSONEach()+`(?))`, string(raw)).Scan(&count); err != nil {
		return "", err
	}
	if count != len(item.AgentGroups) {
		return "", channels.ErrInvalid
	}
	return string(raw), nil
}
