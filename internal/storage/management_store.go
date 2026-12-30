package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/luoye663/NotifyRelay/internal/domain"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
	"github.com/luoye663/NotifyRelay/internal/secrets"
)

type ManagementStore struct {
	DB       *Database
	Defaults management.Settings
	Secrets  *secrets.Manager
	Disk     *operations.DiskMonitor
}

const messageSelect = `SELECT m.id,m.token_name_snapshot,m.caller_ip,m.request_id,m.source,m.group_key,m.route_key,m.title,m.content,m.content_format,m.level,m.url,m.status,m.tags_json,m.metadata_json,m.matched_rules_json,m.scheduled_at_ms,m.expires_at_ms,m.created_at_ms,m.updated_at_ms FROM messages m`

func (s ManagementStore) Messages(ctx context.Context, opts management.ListOptions) (management.Page[management.Message], error) {
	query := messageSelect
	where, args := []string{"1=1"}, []any{}
	if opts.Query != "" {
		match, err := safeFTS(opts.Query, s.DB.Postgres())
		if err != nil {
			return management.Page[management.Message]{}, err
		}
		if s.DB.Postgres() {
			where = append(where, `m.search_terms @@ plainto_tsquery('simple',?)`)
		} else {
			query += ` JOIN messages_fts f ON f.rowid=m.rowid`
			where = append(where, `f.messages_fts MATCH ?`)
		}
		args = append(args, match)
	}
	addTextFilter := func(column, value string) {
		if value != "" {
			where, args = append(where, column+`=?`), append(args, value)
		}
	}
	// 与概览接入量使用同一口径，区分外部 API 消息与通道测试、摘要输出等内部消息。
	switch opts.Origin {
	case "external":
		where = append(where, "m.api_token_id IS NOT NULL")
	case "internal":
		where = append(where, "m.api_token_id IS NULL")
	}
	addTextFilter("m.status", opts.Status)
	addTextFilter("m.level", opts.Level)
	addTextFilter("m.source", opts.Source)
	addTextFilter("m.route_key", opts.RouteKey)
	if opts.FromMS > 0 {
		where, args = append(where, `m.created_at_ms>=?`), append(args, opts.FromMS)
	}
	if opts.ToMS > 0 {
		where, args = append(where, `m.created_at_ms<=?`), append(args, opts.ToMS)
	}
	if opts.Cursor != nil {
		where, args = append(where, `(m.created_at_ms<? OR (m.created_at_ms=? AND m.id<?))`), append(args, opts.Cursor.TimeMS, opts.Cursor.TimeMS, opts.Cursor.ID)
	}
	args = append(args, opts.Limit+1)
	// 同一个只读快照内先翻页再汇总，避免投递写回时消息状态和任务计数错位。
	tx, err := s.DB.Read.BeginTx(ctx, s.DB.snapshot())
	if err != nil {
		return management.Page[management.Message]{}, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, query+` WHERE `+strings.Join(where, ` AND `)+` ORDER BY m.created_at_ms DESC,m.id DESC LIMIT ?`, args...)
	if err != nil {
		return management.Page[management.Message]{}, err
	}
	defer rows.Close()
	items := []management.Message{}
	for rows.Next() {
		item, err := scanMessage(rows)
		if err != nil {
			return management.Page[management.Message]{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return management.Page[management.Message]{}, err
	}
	page := management.Page[management.Message]{Items: items}
	if len(items) > opts.Limit {
		last := items[opts.Limit-1]
		page.Items = items[:opts.Limit]
		page.NextCursor = management.EncodeCursor(management.Cursor{TimeMS: last.CreatedAt.UnixMilli(), ID: last.ID})
	}
	if err := loadDeliverySummaries(ctx, tx, page.Items); err != nil {
		return management.Page[management.Message]{}, err
	}
	return page, nil
}

func loadDeliverySummaries(ctx context.Context, tx *sql.Tx, items []management.Message) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]any, len(items))
	byID := make(map[string]*domain.DeliverySummary, len(items))
	for i := range items {
		ids[i] = items[i].ID
		items[i].DeliverySummary = &domain.DeliverySummary{}
		byID[items[i].ID] = items[i].DeliverySummary
	}
	// 只统计当前页直接关联的任务。摘要输出属于新的消息，不能计入每条原始消息。
	rows, err := tx.QueryContext(ctx, `SELECT message_id,
		count(*) FILTER (WHERE status='pending'), count(*) FILTER (WHERE status='processing'), count(*) FILTER (WHERE status='retry'), count(*) FILTER (WHERE status='succeeded'),
		count(*) FILTER (WHERE status='dead'), count(*) FILTER (WHERE status='cancelled'), count(*) FILTER (WHERE status='skipped')
		FROM deliveries WHERE message_id IN (`+valueRows("?", len(ids))+`) GROUP BY message_id`, ids...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var counts domain.DeliverySummary
		if err := rows.Scan(&id, &counts.Pending, &counts.Processing, &counts.Retry, &counts.Succeeded,
			&counts.Dead, &counts.Cancelled, &counts.Skipped); err != nil {
			return err
		}
		*byID[id] = counts
	}
	return rows.Err()
}

func safeFTS(value string, pg bool) (string, error) {
	words := strings.FieldsFunc(value, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsNumber(r) })
	if len(words) == 0 || len(words) > 12 {
		return "", management.ErrInvalid
	}
	if pg {
		return strings.Join(words, " "), nil
	}
	parts := make([]string, len(words))
	for i, word := range words {
		parts[i] = `"` + word + `"`
	}
	return strings.Join(parts, " AND "), nil
}

func scanMessage(row scanner) (management.Message, error) {
	var item management.Message
	var tags, metadata, rules string
	var scheduled, created, updated int64
	var expires sql.NullInt64
	err := row.Scan(&item.ID, &item.TokenName, &item.CallerIP, &item.RequestID, &item.Source, &item.GroupKey, &item.RouteKey, &item.Title, &item.Content, &item.ContentFormat, &item.Level, &item.URL, &item.Status, &tags, &metadata, &rules, &scheduled, &expires, &created, &updated)
	if err != nil {
		return item, err
	}
	_ = json.Unmarshal([]byte(tags), &item.Tags)
	_ = json.Unmarshal([]byte(metadata), &item.Metadata)
	_ = json.Unmarshal([]byte(rules), &item.MatchedRules)
	item.ScheduledAt, item.CreatedAt, item.UpdatedAt = managementTime(scheduled), managementTime(created), managementTime(updated)
	if expires.Valid {
		item.ExpiresAt = managementTime(expires.Int64)
	}
	return item, nil
}

func managementTime(ms int64) *time.Time { value := time.UnixMilli(ms).UTC(); return &value }

func (s ManagementStore) Message(ctx context.Context, id string) (management.Message, error) {
	item, err := scanMessage(s.DB.Read.QueryRowContext(ctx, messageSelect+` WHERE m.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, management.ErrNotFound
	}
	if err != nil {
		return item, err
	}
	deliveries, err := queryMaps(ctx, s.DB.Read, `SELECT id,channel_id,channel_name_snapshot AS channel_name,provider_type_snapshot AS provider_type,status,attempt_count,max_attempts,created_at_ms,updated_at_ms,completed_at_ms,replay_of_delivery_id FROM deliveries WHERE message_id=? ORDER BY created_at_ms,id`, id)
	if err != nil {
		return item, err
	}
	// 按消息一次读取尝试摘要，避免多通道分别请求详情。只展示实际记录的时间和结果。
	attempts, err := queryMaps(ctx, s.DB.Read, `SELECT a.delivery_id, a.attempt_no, a.started_at_ms, a.finished_at_ms, a.duration_ms,
		a.outcome, a.http_status, a.provider_code
		FROM deliveries d JOIN delivery_attempts a ON a.delivery_id=d.id
		WHERE d.message_id=? ORDER BY a.started_at_ms, a.delivery_id, a.attempt_no`, id)
	if err != nil {
		return item, err
	}
	item.Attempts = attempts
	targets, err := queryMaps(ctx, s.DB.Read, `SELECT dt.route_target_id,dt.bucket_id,b.status,b.aggregation_key,b.item_count,b.stored_count,b.dropped_count,b.window_start_ms,b.window_end_ms FROM message_digest_targets dt JOIN digest_buckets b ON b.id=dt.bucket_id WHERE dt.message_id=? ORDER BY dt.created_at_ms,dt.route_target_id`, id)
	item.Deliveries, item.DigestTargets = deliveries, targets
	return item, err
}

func queryMaps(ctx context.Context, db *sql.DB, query string, args ...any) ([]map[string]any, error) {
	rows, err := db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	columns, _ := rows.Columns()
	result := []map[string]any{}
	for rows.Next() {
		values := make([]any, len(columns))
		refs := make([]any, len(columns))
		for i := range values {
			refs[i] = &values[i]
		}
		if err := rows.Scan(refs...); err != nil {
			return nil, err
		}
		item := map[string]any{}
		for i, column := range columns {
			if bytes, ok := values[i].([]byte); ok {
				item[column] = string(bytes)
			} else {
				item[column] = values[i]
			}
		}
		result = append(result, item)
	}
	return result, rows.Err()
}

func (s ManagementStore) CancelMessage(ctx context.Context, id string, actor management.Actor, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		// 先锁定任务再判断能否取消，避免并发领取已进入投递阶段的消息。
		if s.DB.Postgres() {
			if _, err := tx.ExecContext(ctx, `SELECT id FROM deliveries WHERE message_id=? ORDER BY id FOR UPDATE`, id); err != nil {
				return err
			}
		}
		var status string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM messages WHERE id=?`, id).Scan(&status); errors.Is(err, sql.ErrNoRows) {
			return management.ErrNotFound
		} else if err != nil {
			return err
		}
		if status == "aggregated" || status == "completed" || status == "partial" || status == "failed" || status == "cancelled" {
			return management.ErrConflict
		}
		var blocked bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM deliveries WHERE message_id=? AND status IN ('processing','succeeded','dead')) OR EXISTS(SELECT 1 FROM message_digest_targets WHERE message_id=?)`, id, id).Scan(&blocked); err != nil {
			return err
		}
		if blocked {
			return management.ErrConflict
		}
		ms := now.UnixMilli()
		if _, err := tx.ExecContext(ctx, `UPDATE deliveries SET status='cancelled',completed_at_ms=?,last_error_code='MESSAGE_CANCELLED',last_error_message='message cancelled by administrator',updated_at_ms=? WHERE message_id=? AND status IN ('pending','retry')`, ms, ms, id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE messages SET status='cancelled',updated_at_ms=? WHERE id=? AND status IN ('accepted','routed','no_route')`, ms, id)
		if err != nil {
			return err
		}
		changed, _ := result.RowsAffected()
		if changed == 0 {
			return management.ErrConflict
		}
		summary := `{"previous_status":` + fmt.Sprintf("%q", status) + `}`
		_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,'message.cancel','message',?,?,?,?,?)`, AuditID(), actor.ID, id, actor.RequestID, actor.IPAddress, summary, ms)
		return err
	})
}

func (s ManagementStore) AuditLogs(ctx context.Context, opts management.ListOptions) (management.Page[management.AuditLog], error) {
	where, args := []string{"1=1"}, []any{}
	for _, filter := range []struct{ column, value string }{{"actor_type", opts.Actor}, {"action", opts.Action}, {"resource_type", opts.Resource}} {
		if filter.value != "" {
			where, args = append(where, filter.column+`=?`), append(args, filter.value)
		}
	}
	if opts.FromMS > 0 {
		where, args = append(where, `created_at_ms>=?`), append(args, opts.FromMS)
	}
	if opts.ToMS > 0 {
		where, args = append(where, `created_at_ms<=?`), append(args, opts.ToMS)
	}
	if opts.Cursor != nil {
		where, args = append(where, `(created_at_ms<? OR (created_at_ms=? AND id<?))`), append(args, opts.Cursor.TimeMS, opts.Cursor.TimeMS, opts.Cursor.ID)
	}
	args = append(args, opts.Limit+1)
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id,actor_type,coalesce(actor_id,''),action,resource_type,coalesce(resource_id,''),coalesce(request_id,''),coalesce(ip_address,''),summary_json,created_at_ms FROM audit_logs WHERE `+strings.Join(where, ` AND `)+` ORDER BY created_at_ms DESC,id DESC LIMIT ?`, args...)
	if err != nil {
		return management.Page[management.AuditLog]{}, err
	}
	defer rows.Close()
	items := []management.AuditLog{}
	for rows.Next() {
		var item management.AuditLog
		var summary string
		var created int64
		if err := rows.Scan(&item.ID, &item.ActorType, &item.ActorID, &item.Action, &item.ResourceType, &item.ResourceID, &item.RequestID, &item.IPAddress, &summary, &created); err != nil {
			return management.Page[management.AuditLog]{}, err
		}
		_ = json.Unmarshal([]byte(summary), &item.Summary)
		item.CreatedAt = time.UnixMilli(created).UTC()
		items = append(items, item)
	}
	page := management.Page[management.AuditLog]{Items: items}
	if len(items) > opts.Limit {
		last := items[opts.Limit-1]
		page.Items = items[:opts.Limit]
		page.NextCursor = management.EncodeCursor(management.Cursor{TimeMS: last.CreatedAt.UnixMilli(), ID: last.ID})
	}
	return page, rows.Err()
}

func (s ManagementStore) Trends(ctx context.Context, now time.Time, history time.Duration) (management.Trends, error) {
	// 与列表的起止毫秒（含两端）保持一致。七天按半天分组，其他范围均分为 12 段。
	count := 12
	if history == 7*24*time.Hour {
		count = 14
	}
	step := history.Milliseconds() / int64(count)
	if step <= 0 || history.Milliseconds()%int64(count) != 0 {
		return management.Trends{}, management.ErrInvalid
	}
	to := now.UnixMilli()
	from := to - history.Milliseconds() + 1
	result := management.Trends{FromMS: from, ToMS: to, Buckets: make([]management.TrendBucket, count)}
	for i := range result.Buckets {
		result.Buckets[i].StartMS = from + int64(i)*step
	}
	// 分开聚合，避免一条消息的多个通道或重放任务重复计入接入量。
	rows, err := s.DB.Read.QueryContext(ctx, `
		SELECT (created_at_ms-?1)/?2 AS slot, count(*),count(*) FILTER (WHERE status='no_route'),0,0,0
		FROM messages WHERE api_token_id IS NOT NULL AND created_at_ms BETWEEN ?1 AND ?3 GROUP BY slot
		UNION ALL
		SELECT (created_at_ms-?1)/?2 AS slot, 0,0,count(*),count(*) FILTER (WHERE status='succeeded'),count(*) FILTER (WHERE status='dead')
		FROM deliveries WHERE created_at_ms BETWEEN ?1 AND ?3 GROUP BY slot`, from, step, to)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var slot int
		var item management.TrendBucket
		if err := rows.Scan(&slot, &item.Ingest, &item.NoRoute, &item.Deliveries, &item.Succeeded, &item.Dead); err != nil {
			return result, err
		}
		b := &result.Buckets[slot]
		b.Ingest += item.Ingest
		b.NoRoute += item.NoRoute
		b.Deliveries += item.Deliveries
		b.Succeeded += item.Succeeded
		b.Dead += item.Dead
	}
	return result, rows.Err()
}

func (s ManagementStore) Dashboard(ctx context.Context, now time.Time) (management.Dashboard, error) {
	result := management.Dashboard{DatabaseDriver: s.DB.Options.Driver, Ingest: map[string]int64{}, Deliveries: map[string]int64{}}
	var ingest1H, ingest24H int64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT count(*) FILTER (WHERE created_at_ms>=?),count(*) FROM messages WHERE api_token_id IS NOT NULL AND created_at_ms>=?`, now.Add(-time.Hour).UnixMilli(), now.Add(-24*time.Hour).UnixMilli()).Scan(&ingest1H, &ingest24H); err != nil {
		return result, err
	}
	result.Ingest["1h"], result.Ingest["24h"] = ingest1H, ingest24H
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT status,count(*) FROM deliveries GROUP BY status`)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var status string
		var count int64
		if err := rows.Scan(&status, &count); err != nil {
			rows.Close()
			return result, err
		}
		result.Deliveries[status] = count
	}
	rows.Close()
	var oldest sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT count(*),min(created_at_ms) FROM deliveries WHERE status IN ('pending','retry','processing')`).Scan(&result.Pending, &oldest); err != nil {
		return result, err
	}
	if oldest.Valid {
		result.OldestPendingAt = managementTime(oldest.Int64)
	}
	result.RecentFailures, err = queryMaps(ctx, s.DB.Read, `SELECT id,channel_name_snapshot AS channel_name,status,last_error_code,updated_at_ms FROM deliveries WHERE status IN ('dead','retry') ORDER BY updated_at_ms DESC,id DESC LIMIT 5`)
	if err != nil {
		return result, err
	}
	result.Channels, err = queryMaps(ctx, s.DB.Read, `SELECT id,name,provider_type,enabled,health_status,consecutive_failures,blocked_until_ms,last_error_code FROM channels WHERE archived_at_ms IS NULL ORDER BY name,id`)
	if err != nil {
		return result, err
	}
	result.Warnings, err = queryMaps(ctx, s.DB.Read, `SELECT id,action,resource_type,resource_id,summary_json,created_at_ms FROM audit_logs WHERE actor_type='system' OR action LIKE '%error%' OR action LIKE '%failed%' ORDER BY created_at_ms DESC LIMIT 10`)
	if err != nil {
		return result, err
	}
	if s.Disk != nil {
		disk := s.Disk.Snapshot()
		result.DatabaseBytes, result.WALBytes, result.DiskFreeBytes = disk.DatabaseBytes, disk.WALBytes, disk.FreeBytes
		settings, settingsErr := s.Settings(ctx)
		if settingsErr != nil {
			return result, settingsErr
		}
		protection := operations.EvaluateStorage(disk, settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent)
		result.StorageProtected, result.StorageProtectionReason = protection.Critical, protection.Reason
	}
	return result, nil
}

func (s ManagementStore) defaultSettings() management.Settings {
	result := s.Defaults
	result.UpdateInterval = 120
	result.AgentWSSInnerTLS = true
	if result.PushTransportMode == "" {
		result.PushTransportMode, result.PushWSSInnerTLS, result.PushWSSMaxHeartbeat = "tcp", true, 60
	}
	if result.CompletedDays == 0 {
		result.CompletedDays = 7
	}
	if result.DeadDays == 0 {
		result.DeadDays = 30
	}
	if result.AuditDays == 0 {
		result.AuditDays = 90
	}
	if result.RuntimeSampleIntervalSeconds == 0 {
		result.RuntimeSampleIntervalSeconds = observability.DefaultRuntimeSampleInterval
	}
	if result.RuntimeHistoryRetentionHours == 0 {
		result.RuntimeHistoryRetentionHours = observability.DefaultRuntimeRetentionHours
	}
	if result.MaxPendingDeliveries == 0 {
		result.MaxPendingDeliveries = 200000
	}
	if result.MaxOpenDigestBuckets == 0 {
		result.MaxOpenDigestBuckets = 10000
	}
	if result.MaxDatabaseBytes == 0 {
		result.MaxDatabaseBytes = 5 << 30
	}
	if result.MinFreeDiskBytes == 0 {
		result.MinFreeDiskBytes = 2 << 30
	}
	if result.MinFreeDiskPercent == 0 {
		result.MinFreeDiskPercent = 10
	}
	if result.Timezone == "" {
		result.Timezone = "UTC"
	}
	if result.TokenRevealTTLSeconds == 0 {
		result.TokenRevealTTLSeconds = 120
	}
	if result.RetryPolicy.IsZero() {
		result.RetryPolicy = retrypolicy.Default()
	}
	result.Effective = []string{"update_check_interval_minutes", "completed_days", "dead_days", "audit_days", "runtime_sample_interval_seconds", "runtime_history_retention_hours", "max_pending_deliveries", "ingest_memory_budget_mib", "max_open_digest_buckets", "max_database_bytes", "min_free_disk_bytes", "min_free_disk_percent", "token_reveal_ttl_seconds", "retry_policy"}
	result.Effective = append(result.Effective, "agent_wss_inner_tls", "push_enabled", "push_public_addr", "push_transport_mode", "push_wss_url", "push_wss_inner_tls", "push_wss_max_heartbeat", "turnstile_enabled", "turnstile_site_key", "turnstile_secret_configured")
	result.RestartRequired = []string{}
	return result
}

type settingsRecord struct {
	management.Settings
	ProxyCipherVersion int    `json:"proxy_cipher_version,omitempty"`
	ProxyNonce         string `json:"proxy_nonce,omitempty"`
	ProxyCiphertext    string `json:"proxy_ciphertext,omitempty"`
}

var settingsProxyAAD = []byte("notifyrelay:settings:outbound_proxy")

func (s ManagementStore) settingsRecord(ctx context.Context) (settingsRecord, error) {
	record := settingsRecord{Settings: s.defaultSettings()}
	var raw string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT value_json FROM app_settings WHERE key='system'`).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return record, nil
	}
	if err != nil {
		return record, err
	}
	if err := json.Unmarshal([]byte(raw), &record); err != nil {
		return record, err
	}
	if record.RetentionDays > 0 {
		record.CompletedDays = record.RetentionDays
	}
	if record.BacklogWarningThreshold > 0 {
		record.MaxPendingDeliveries = record.BacklogWarningThreshold
	}
	return record, nil
}

func (s ManagementStore) Settings(ctx context.Context) (management.Settings, error) {
	record, err := s.settingsRecord(ctx)
	if err != nil {
		return management.Settings{}, err
	}
	result := record.Settings
	if policy, policyErr := activeRetryPolicy(ctx, s.DB.Read); policyErr != nil {
		return management.Settings{}, policyErr
	} else {
		result.RetryPolicy = policy
	}
	result.OutboundProxyConfigured = result.OutboundProxyURL != "" || record.ProxyCiphertext != ""
	result.TurnstileSecretConfigured = result.TurnstileSecretKey != ""
	result.RetentionDays, result.BacklogWarningThreshold = 0, 0
	result.Effective = s.defaultSettings().Effective
	result.RestartRequired = s.defaultSettings().RestartRequired
	return result, nil
}

// RuntimeSettings is used only during process assembly. It reads legacy encrypted
// proxy URLs so administrators can replace or clear them after upgrading.
func (s ManagementStore) RuntimeSettings(ctx context.Context) (management.Settings, error) {
	record, err := s.settingsRecord(ctx)
	if err != nil {
		return management.Settings{}, err
	}
	result := record.Settings
	if policy, policyErr := activeRetryPolicy(ctx, s.DB.Read); policyErr != nil {
		return management.Settings{}, policyErr
	} else {
		result.RetryPolicy = policy
	}
	if result.OutboundProxyURL == "" && record.ProxyCiphertext != "" {
		if s.Secrets == nil {
			return management.Settings{}, errors.New("settings secret manager unavailable")
		}
		nonce, nonceErr := base64.RawStdEncoding.DecodeString(record.ProxyNonce)
		ciphertext, cipherErr := base64.RawStdEncoding.DecodeString(record.ProxyCiphertext)
		if nonceErr != nil || cipherErr != nil {
			return management.Settings{}, errors.New("settings proxy ciphertext invalid")
		}
		values, decryptErr := s.Secrets.Decrypt(secrets.Ciphertext{Version: record.ProxyCipherVersion, Nonce: nonce, Ciphertext: ciphertext}, settingsProxyAAD)
		if decryptErr != nil {
			return management.Settings{}, errors.New("settings proxy could not be decrypted")
		}
		result.OutboundProxyURL = values["url"]
	}
	return result, nil
}
func (s ManagementStore) UpdateSettings(ctx context.Context, value management.Settings, actor management.Actor, now time.Time) (management.Settings, error) {
	if value.RetryPolicy.IsZero() {
		value.RetryPolicy = retrypolicy.Default()
	}
	record, err := s.settingsRecord(ctx)
	if err != nil {
		return value, err
	}
	if !value.UseOutboundProxy {
		value.OutboundProxyURL = ""
		record.ProxyCipherVersion, record.ProxyNonce, record.ProxyCiphertext = 0, "", ""
	} else if value.OutboundProxyURL != "" {
		// New settings use the ordinary JSON field. Clear any obsolete encrypted value.
		record.ProxyCipherVersion, record.ProxyNonce, record.ProxyCiphertext = 0, "", ""
	} else {
		value.OutboundProxyURL = record.Settings.OutboundProxyURL
	}
	if value.TurnstileClearSecret {
		value.TurnstileSecretKey = ""
	} else if value.TurnstileSecretKey == "" {
		value.TurnstileSecretKey = record.Settings.TurnstileSecretKey
	}
	value.TurnstileClearSecret = false
	value.TurnstileSecretConfigured = value.TurnstileSecretKey != ""
	if value.TurnstileEnabled && (value.TurnstileSiteKey == "" || value.TurnstileSecretKey == "") {
		return value, management.ErrInvalid
	}
	value.RetentionDays, value.BacklogWarningThreshold = 0, 0
	value.Effective = s.defaultSettings().Effective
	value.RestartRequired = s.defaultSettings().RestartRequired
	value.OutboundProxyConfigured = false
	record.Settings = value
	value.OutboundProxyConfigured = value.OutboundProxyURL != "" || record.ProxyCiphertext != ""
	raw, err := json.Marshal(record)
	if err != nil {
		return value, err
	}
	err = s.DB.scopedTx(ctx, settingsScope, func(tx *sql.Tx) error {
		if _, err := activateRetryPolicy(ctx, tx, value.RetryPolicy, now); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO app_settings(key,value_json,updated_at_ms) VALUES('system',?,?) ON CONFLICT(key) DO UPDATE SET value_json=excluded.value_json,updated_at_ms=excluded.updated_at_ms`, string(raw), now.UnixMilli()); err != nil {
			return err
		}
		summary := fmt.Sprintf(`{"agent_wss_inner_tls":%t,"push_wss_inner_tls":%t,"changed":["retention","runtime_metrics","queue","ingest_memory","storage","timezone","outbound_policy","outbound_proxy_configured","push","turnstile","token_reveal_ttl","retry_policy"]}`, value.AgentWSSInnerTLS, value.PushWSSInnerTLS)
		_, err := tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,'settings.update','settings','system',?,?,?,?)`, AuditID(), actor.ID, actor.RequestID, actor.IPAddress, summary, now.UnixMilli())
		return err
	})
	return value, err
}

func activeRetryPolicy(ctx context.Context, db interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}) (retrypolicy.Policy, error) {
	var raw string
	if err := db.QueryRowContext(ctx, `SELECT policy_json FROM retry_policies WHERE active=1`).Scan(&raw); err != nil {
		return retrypolicy.Policy{}, err
	}
	var policy retrypolicy.Policy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return retrypolicy.Policy{}, err
	}
	return policy, policy.Validate()
}

func activateRetryPolicy(ctx context.Context, tx *sql.Tx, policy retrypolicy.Policy, now time.Time) (string, error) {
	if err := policy.Validate(); err != nil {
		return "", err
	}
	raw, err := json.Marshal(policy)
	if err != nil {
		return "", err
	}
	digest := sha256.Sum256(raw)
	hash := hex.EncodeToString(digest[:])
	if _, err = tx.ExecContext(ctx, `UPDATE retry_policies SET active=0 WHERE active=1 AND policy_hash<>?`, hash); err != nil {
		return "", err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO retry_policies(id,policy_json,policy_hash,active,created_at_ms) VALUES(?,?,?,?,?) ON CONFLICT(policy_hash) DO UPDATE SET active=1`, hash, string(raw), hash, 1, now.UnixMilli()); err != nil {
		return "", err
	}
	var id string
	err = tx.QueryRowContext(ctx, `SELECT id FROM retry_policies WHERE policy_hash=?`, hash).Scan(&id)
	return id, err
}
