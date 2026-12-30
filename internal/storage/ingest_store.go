package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/routing"
)

const (
	maxPendingDeliveries       = 200000
	maxDatabaseBytes     int64 = 5 << 30
)

const DefaultMaxOpenDigestBuckets = 10000

// 直发和入库通常只涉及少数通道。让 unnest 在执行时取得数组，避免 PostgreSQL
// 因为小数组的行数估算偏低而重复规划同一个按主键查找的语句。
const pgIngestChannelIDs = `unnest((SELECT ?::text[]))`

type IngestStore struct {
	DB                   *Database
	MaxOpenDigestBuckets int
	Settings             func(context.Context) (management.Settings, error)
	Disk                 *operations.DiskMonitor
}

func (s IngestStore) channelIDParam(ids []string) any {
	if s.DB.Postgres() {
		return ids
	}
	raw, _ := json.Marshal(ids)
	return string(raw)
}

func (s IngestStore) DirectShortIDs(ctx context.Context, allowed []string) (map[string]string, error) {
	query := `SELECT a.short_id, a.channel_id
        FROM json_each(?) ids JOIN channel_short_ids a ON a.channel_id=ids.value AND a.active=1`
	if s.DB.Postgres() {
		// 每个通道至多一个启用的短 ID。逐个探测部分唯一索引，避免为小白名单扫描整个表。
		query = `SELECT a.short_id,a.channel_id FROM ` + pgIngestChannelIDs + ` ids(cid)
            CROSS JOIN LATERAL (SELECT short_id,channel_id FROM channel_short_ids WHERE channel_id=ids.cid AND active=1 LIMIT 1) a`
	}
	rows, err := s.DB.Read.QueryContext(ctx, query, s.channelIDParam(allowed))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make(map[string]string)
	for rows.Next() {
		var shortID, channelID string
		if err := rows.Scan(&shortID, &channelID); err != nil {
			return nil, err
		}
		result[shortID] = channelID
	}
	return result, rows.Err()
}

func (s IngestStore) DirectTargets(ctx context.Context, ids []string) ([]routing.Target, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	source, filter := "channels c", " WHERE c.id IN(SELECT value FROM json_each(?))"
	if s.DB.Postgres() {
		// 即使建库初期缓存了计划，也只按主键查找已授权的目标，再为其匹配模板。
		source, filter = pgIngestChannelIDs+` ids(cid) CROSS JOIN LATERAL (SELECT * FROM channels WHERE id=ids.cid LIMIT 1) c`, ""
	}
	// 保留缺少模板或已归档的授权通道，以便接入层给出准确的配置错误。
	// Fake 原来没有内置模板，已有自定义模板仍优先于新增的兜底模板。
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT c.id,c.name,c.provider_type,c.config_json,c.config_version,c.max_attempts,c.enabled,c.archived_at_ms,
            coalesce(mt.id,''),coalesce(mt.format,''),coalesce(mt.subject_template,''),coalesce(mt.title_template,''),
            coalesce(mt.body_template,''),coalesce(mt.extra_template_json,'{}'),coalesce(mt.variable_definitions_json,'[]'),coalesce(mt.version,0)
            FROM `+source+` LEFT JOIN message_templates mt ON mt.id=(
                SELECT id FROM message_templates WHERE provider_type=c.provider_type AND enabled=1 AND archived_at_ms IS NULL
                ORDER BY id='builtin.fake.text',is_builtin DESC,created_at_ms,id LIMIT 1
            )`+filter, s.channelIDParam(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := make(map[string]int, len(ids))
	result := make([]routing.Target, 0, len(ids))
	for rows.Next() {
		var target routing.Target
		var archived sql.NullInt64
		var extra, definitions string
		if err := rows.Scan(&target.Channel.ID, &target.Channel.Name, &target.Channel.ProviderType, &target.Channel.ConfigJSON, &target.Channel.ConfigVersion,
			&target.Channel.MaxAttempts, &target.Channel.Enabled, &archived, &target.Template.ID, &target.Template.Draft.Format, &target.Template.Draft.SubjectTemplate,
			&target.Template.Draft.TitleTemplate, &target.Template.Draft.BodyTemplate, &extra, &definitions, &target.Template.Version); err != nil {
			return nil, err
		}
		id := target.Channel.ID
		target.ID = "direct:" + id
		target.ChannelID = id
		target.TemplateID = target.Template.ID
		target.DeliveryMode = "immediate"
		target.Enabled = true
		target.Direct = true
		target.AggregateMaxItems = 100
		target.AggregateOverflow = "count_only"
		target.Channel.Archived = archived.Valid
		target.Template.ProviderType = target.Channel.ProviderType
		target.Template.Enabled = target.Template.ID != ""
		target.Template.Draft.ExtraTemplateFields = map[string]string{}
		if err := json.Unmarshal([]byte(extra), &target.Template.Draft.ExtraTemplateFields); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(definitions), &target.Template.Draft.VariableDefinitions); err != nil {
			return nil, err
		}
		found[id] = len(result)
		result = append(result, target)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// 两个数据库均不保证批量查询的结果顺序，按请求中的首次出现顺序还原。
	ordered := make([]routing.Target, len(ids))
	for i, id := range ids {
		index, ok := found[id]
		if !ok {
			return nil, ingest.ErrPermission
		}
		ordered[i] = result[index]
	}
	return ordered, nil
}

// 一个提交批次使用同一份配置检查磁盘和容量。待投递计数仍在写事务内读取。
func (s IngestStore) ingestSettings(ctx context.Context) (management.Settings, error) {
	settings := management.Settings{MaxDatabaseBytes: maxDatabaseBytes, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10}
	if s.Settings != nil {
		value, err := s.Settings(ctx)
		if err != nil {
			return management.Settings{}, err
		}
		settings = value
	}
	if s.Disk != nil {
		protection := operations.EvaluateStorage(s.Disk.Snapshot(), settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent)
		if protection.Critical {
			return management.Settings{}, ingest.ErrProtected
		}
	}
	if settings.MaxPendingDeliveries <= 0 {
		settings.MaxPendingDeliveries = maxPendingDeliveries
	}
	if settings.MaxOpenDigestBuckets <= 0 {
		settings.MaxOpenDigestBuckets = DefaultMaxOpenDigestBuckets
	}
	if s.MaxOpenDigestBuckets > 0 {
		settings.MaxOpenDigestBuckets = s.MaxOpenDigestBuckets
	}
	return settings, nil
}

func (s IngestStore) Status(ctx context.Context, tokenID, messageID string) (ingest.MessageStatus, error) {
	var result ingest.MessageStatus
	var created, updated int64
	summary := &result.DeliverySummary
	// 在同一快照完成授权与各状态汇总，避免两次读取之间发生领取或完成。
	err := s.DB.Read.QueryRowContext(ctx, `SELECT m.id,m.status,m.created_at_ms,m.updated_at_ms,count(d.id),
        (SELECT count(*) FROM message_digest_targets i WHERE i.message_id=m.id),
        count(*) FILTER(WHERE d.status='pending'),count(*) FILTER(WHERE d.status='processing'),
        count(*) FILTER(WHERE d.status='retry'),count(*) FILTER(WHERE d.status='succeeded'),
        count(*) FILTER(WHERE d.status='dead'),count(*) FILTER(WHERE d.status='cancelled'),
        count(*) FILTER(WHERE d.status='skipped')
        FROM messages m LEFT JOIN deliveries d ON d.message_id=m.id
        WHERE m.id=? AND m.api_token_id=? GROUP BY m.id`, messageID, tokenID).Scan(
		&result.MessageID, &result.Status, &created, &updated, &result.DeliveryCount, &result.DigestTargetCount,
		&summary.Pending, &summary.Processing, &summary.Retry, &summary.Succeeded, &summary.Dead, &summary.Cancelled, &summary.Skipped)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ingest.ErrNotFound
	}
	if err != nil {
		return result, err
	}
	result.CreatedAt, result.UpdatedAt = fromMillis(created), fromMillis(updated)
	return result, nil
}
