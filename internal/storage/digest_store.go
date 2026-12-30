package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

type DigestStore struct {
	DB    *Database
	Grace time.Duration
}

func (s DigestStore) ClaimDue(ctx context.Context, owner string, limit int, now, leaseUntil time.Time) ([]digest.Claim, error) {
	grace := s.Grace
	if grace == 0 {
		grace = digest.ClaimGrace
	}
	items := []digest.Claim{}
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		due := s.DB.LockedIDs(`SELECT id FROM digest_buckets WHERE status='open' AND window_end_ms<=? ORDER BY window_end_ms,id LIMIT ?`)
		rows, err := tx.QueryContext(ctx, `UPDATE digest_buckets SET status='processing',lease_owner=?,lease_token=`+s.DB.leaseToken()+`,lease_until_ms=?,last_error=NULL,updated_at_ms=? WHERE id IN (`+due+`) RETURNING id,lease_token`, owner, millis(leaseUntil), millis(now), millis(now.Add(-grace)), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item digest.Claim
			if err := rows.Scan(&item.ID, &item.LeaseToken); err != nil {
				return err
			}
			items = append(items, item)
		}
		return rows.Err()
	})
	return items, err
}

func (s DigestStore) NextAction(ctx context.Context) (digest.Schedule, bool, error) {
	var open, lease sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(window_end_ms) FROM digest_buckets`+s.DB.index("idx_digest_due")+` WHERE status='open'`).Scan(&open); err != nil {
		return digest.Schedule{}, false, err
	}
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(lease_until_ms) FROM digest_buckets`+s.DB.index("idx_digest_lease")+` WHERE status='processing'`).Scan(&lease); err != nil {
		return digest.Schedule{}, false, err
	}
	var result digest.Schedule
	if open.Valid {
		result.At = fromMillis(open.Int64).Add(digest.ClaimGrace)
	}
	if lease.Valid {
		leaseAt := fromMillis(lease.Int64)
		if result.At.IsZero() || !result.At.Before(leaseAt) {
			result.At = leaseAt
			result.Recover = true
		}
	}
	return result, !result.At.IsZero(), nil
}

func (s DigestStore) LoadClaim(ctx context.Context, claim digest.Claim) (digest.Work, error) {
	var item digest.Work
	var start, end int64
	var maxOverride sql.NullInt64
	var channelArchived, templateArchived, digestArchived sql.NullInt64
	var templateEnabled, digestEnabled int
	var templateExtra, templateDefinitions, digestExtra, digestDefinitions string
	err := s.DB.Read.QueryRowContext(ctx, `SELECT b.id,b.lease_token,b.route_target_id,t.rule_id,b.aggregation_key,b.window_start_ms,b.window_end_ms,b.item_count,b.stored_count,b.dropped_count,t.delivery_priority,t.max_attempts_override,c.id,c.name,c.provider_type,c.config_json,c.config_version,c.max_attempts,c.archived_at_ms,mt.id,mt.version,mt.format,coalesce(mt.subject_template,''),coalesce(mt.title_template,''),mt.body_template,mt.extra_template_json,mt.variable_definitions_json,mt.enabled,mt.archived_at_ms,dt.id,dt.version,dt.format,coalesce(dt.subject_template,''),coalesce(dt.title_template,''),dt.body_template,dt.extra_template_json,dt.variable_definitions_json,dt.enabled,dt.archived_at_ms FROM digest_buckets b JOIN routing_rule_targets t ON t.id=b.route_target_id JOIN channels c ON c.id=b.channel_id JOIN message_templates mt ON mt.id=b.template_id JOIN message_templates dt ON dt.id='builtin.digest.summary' WHERE b.id=? AND b.status='processing' AND b.lease_token=?`, claim.ID, claim.LeaseToken).Scan(&item.ID, &item.LeaseToken, &item.RouteTargetID, &item.RuleID, &item.AggregationKey, &start, &end, &item.ItemCount, &item.StoredCount, &item.DroppedCount, &item.Priority, &maxOverride, &item.Channel.ID, &item.Channel.Name, &item.Channel.ProviderType, &item.Channel.ConfigJSON, &item.Channel.ConfigVersion, &item.Channel.MaxAttempts, &channelArchived, &item.Template.ID, &item.Template.Version, &item.Template.Draft.Format, &item.Template.Draft.SubjectTemplate, &item.Template.Draft.TitleTemplate, &item.Template.Draft.BodyTemplate, &templateExtra, &templateDefinitions, &templateEnabled, &templateArchived, &item.DigestTemplate.ID, &item.DigestTemplate.Version, &item.DigestTemplate.Draft.Format, &item.DigestTemplate.Draft.SubjectTemplate, &item.DigestTemplate.Draft.TitleTemplate, &item.DigestTemplate.Draft.BodyTemplate, &digestExtra, &digestDefinitions, &digestEnabled, &digestArchived)
	if errors.Is(err, sql.ErrNoRows) {
		return item, digest.ErrConflict
	}
	if err != nil {
		return item, err
	}
	if channelArchived.Valid || templateArchived.Valid || digestArchived.Valid || templateEnabled != 1 || digestEnabled != 1 {
		return item, errors.New("digest channel or template is archived or disabled")
	}
	item.WindowStart, item.WindowEnd = fromMillis(start), fromMillis(end)
	if maxOverride.Valid {
		value := int(maxOverride.Int64)
		item.MaxAttemptsOverride = &value
	}
	item.Template.Draft.ExtraTemplateFields = map[string]string{}
	item.DigestTemplate.Draft.ExtraTemplateFields = map[string]string{}
	if err := json.Unmarshal([]byte(templateExtra), &item.Template.Draft.ExtraTemplateFields); err != nil {
		return item, errors.New("target template extra fields are invalid")
	}
	if err := json.Unmarshal([]byte(digestExtra), &item.DigestTemplate.Draft.ExtraTemplateFields); err != nil {
		return item, errors.New("digest template extra fields are invalid")
	}
	if err := json.Unmarshal([]byte(templateDefinitions), &item.Template.Draft.VariableDefinitions); err != nil {
		return item, errors.New("target template variable definitions are invalid")
	}
	if err := json.Unmarshal([]byte(digestDefinitions), &item.DigestTemplate.Draft.VariableDefinitions); err != nil {
		return item, errors.New("digest template variable definitions are invalid")
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT m.id,m.title,m.content,m.content_format,m.level,m.source,m.route_key,m.url,m.tags_json,m.metadata_json,m.created_at_ms,m.scheduled_at_ms FROM digest_bucket_items i JOIN messages m ON m.id=i.message_id WHERE i.bucket_id=? ORDER BY i.sequence_no`, claim.ID)
	if err != nil {
		return item, err
	}
	defer rows.Close()
	item.Items = []templates.TemplateMessage{}
	for rows.Next() {
		var message templates.TemplateMessage
		var tags, metadata string
		var created, scheduled int64
		if err := rows.Scan(&message.ID, &message.Title, &message.Content, &message.ContentFormat, &message.Level, &message.Source, &message.RouteKey, &message.URL, &tags, &metadata, &created, &scheduled); err != nil {
			return item, err
		}
		if err := json.Unmarshal([]byte(tags), &message.Tags); err != nil {
			return item, errors.New("digest sample tags are invalid")
		}
		if err := json.Unmarshal([]byte(metadata), &message.Metadata); err != nil {
			return item, errors.New("digest sample metadata is invalid")
		}
		message.CreatedAt, message.ScheduledAt = fromMillis(created), fromMillis(scheduled)
		item.Items = append(item.Items, message)
	}
	return item, rows.Err()
}

func (s DigestStore) Complete(ctx context.Context, claim digest.Claim, output digest.Output) (bool, error) {
	completed := false
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		// 解绑会先锁通道、删除设备，再取消摘要桶。生成原生推送时也按相同顺序锁定通道。
		if s.DB.Postgres() && output.ProviderType == "notifyrelay" {
			if _, err := tx.ExecContext(ctx, "SELECT id FROM channels WHERE id=? FOR SHARE", output.ChannelID); err != nil {
				return err
			}
		}
		var current string
		var existing sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT status,output_message_id FROM digest_buckets WHERE id=? AND lease_token=?`+s.DB.forUpdate(), claim.ID, claim.LeaseToken).Scan(&current, &existing)
		if errors.Is(err, sql.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if current != "processing" || existing.Valid {
			return nil
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO messages(id,request_id,source,route_key,title,content,content_format,level,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,'system:digest',?,?,?,'text',?,?,?,?, 'routed',?,?,?)`, output.MessageID, output.RequestID, output.RouteKey, output.Title, output.Content, output.Level, output.TagsJSON, output.MetadataJSON, output.MatchedRulesJSON, millis(output.ScheduledAt), millis(output.CreatedAt), millis(output.CreatedAt))
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id) VALUES(?,?,?,?,'system',?,?,?,?,'pending',?,?,?,?,?,?,?,(SELECT id FROM retry_policies WHERE active=1))`, output.DeliveryID, output.MessageID, output.ChannelID, output.TemplateID, output.ChannelName, output.ProviderType, output.ChannelConfigVersion, output.TemplateVersion, output.Priority, output.PayloadJSON, output.PayloadHash, output.MaxAttempts, millis(output.CreatedAt), millis(output.CreatedAt), millis(output.CreatedAt))
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE digest_buckets SET status='flushed',output_message_id=?,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error=NULL,updated_at_ms=? WHERE id=? AND status='processing' AND lease_token=?`, output.MessageID, millis(output.CreatedAt), claim.ID, claim.LeaseToken)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected != 1 {
			return digest.ErrConflict
		}
		completed = true
		return insertDigestAudit(ctx, tx, digest.Actor{}, "digest.flush", claim.ID, map[string]any{"message_id": output.MessageID, "delivery_id": output.DeliveryID}, output.CreatedAt, "system")
	})
	return completed, err
}

func (s DigestStore) MarkError(ctx context.Context, claim digest.Claim, message string, now time.Time) (bool, error) {
	updated := false
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE digest_buckets SET status='error',lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error=?,updated_at_ms=? WHERE id=? AND status='processing' AND lease_token=?`, safeError(message), millis(now), claim.ID, claim.LeaseToken)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return nil
		}
		updated = true
		return insertDigestAudit(ctx, tx, digest.Actor{}, "digest.error", claim.ID, map[string]any{"error": safeError(message)}, now, "system")
	})
	return updated, err
}

func (s DigestStore) RecoverExpired(ctx context.Context, now time.Time, limit int) (int, error) {
	expired := s.DB.LockedIDs(`SELECT id FROM digest_buckets WHERE status='processing' AND lease_until_ms<? ORDER BY lease_until_ms LIMIT ?`)
	result, err := s.DB.Write.ExecContext(ctx, `UPDATE digest_buckets SET status='open',lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error='digest lease expired and was recovered',updated_at_ms=? WHERE id IN (`+expired+`)`, millis(now), millis(now), limit)
	if err != nil {
		return 0, err
	}
	count, _ := result.RowsAffected()
	return int(count), nil
}

func (s DigestStore) List(ctx context.Context, status string, limit int) ([]digest.Bucket, error) {
	query := bucketSelect
	args := []any{}
	if status != "" {
		query += ` WHERE b.status=?`
		args = append(args, status)
	}
	query += ` ORDER BY b.updated_at_ms DESC,b.id DESC LIMIT ?`
	args = append(args, limit)
	rows, err := s.DB.Read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []digest.Bucket{}
	for rows.Next() {
		item, err := scanBucket(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s DigestStore) Get(ctx context.Context, id string) (digest.Bucket, error) {
	item, err := scanBucket(s.DB.Read.QueryRowContext(ctx, bucketSelect+` WHERE b.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, digest.ErrNotFound
	}
	if err != nil {
		return item, err
	}
	workRows, err := s.DB.Read.QueryContext(ctx, `SELECT m.id,m.title,m.content,m.content_format,m.level,m.source,m.route_key,m.url,m.tags_json,m.metadata_json,m.created_at_ms,m.scheduled_at_ms FROM digest_bucket_items i JOIN messages m ON m.id=i.message_id WHERE i.bucket_id=? ORDER BY i.sequence_no`, id)
	if err != nil {
		return item, err
	}
	defer workRows.Close()
	item.Items = []templates.TemplateMessage{}
	for workRows.Next() {
		var message templates.TemplateMessage
		var tags, metadata string
		var created, scheduled int64
		if err := workRows.Scan(&message.ID, &message.Title, &message.Content, &message.ContentFormat, &message.Level, &message.Source, &message.RouteKey, &message.URL, &tags, &metadata, &created, &scheduled); err != nil {
			return item, err
		}
		_ = json.Unmarshal([]byte(tags), &message.Tags)
		_ = json.Unmarshal([]byte(metadata), &message.Metadata)
		message.CreatedAt, message.ScheduledAt = fromMillis(created), fromMillis(scheduled)
		item.Items = append(item.Items, message)
	}
	return item, workRows.Err()
}

func (s DigestStore) Close(ctx context.Context, id string, actor digest.Actor, now time.Time) error {
	return s.changeState(ctx, id, actor, now, "digest.close", `UPDATE digest_buckets SET window_end_ms=CASE WHEN window_end_ms>? THEN ? ELSE window_end_ms END,updated_at_ms=? WHERE id=? AND status='open'`, millis(now), millis(now), millis(now), id)
}

func (s DigestStore) Retry(ctx context.Context, id string, actor digest.Actor, now time.Time) error {
	return s.changeState(ctx, id, actor, now, "digest.retry", `UPDATE digest_buckets SET status='open',window_end_ms=CASE WHEN window_end_ms>? THEN ? ELSE window_end_ms END,last_error=NULL,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,updated_at_ms=? WHERE id=? AND status='error'`, millis(now), millis(now), millis(now), id)
}

func (s DigestStore) changeState(ctx context.Context, id string, actor digest.Actor, now time.Time, action, statement string, args ...any) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, statement, args...)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			var exists int
			if err := tx.QueryRowContext(ctx, `SELECT 1 FROM digest_buckets WHERE id=?`, id).Scan(&exists); errors.Is(err, sql.ErrNoRows) {
				return digest.ErrNotFound
			} else if err != nil {
				return err
			}
			return digest.ErrConflict
		}
		return insertDigestAudit(ctx, tx, actor, action, id, map[string]any{}, now, "admin")
	})
}

func (s DigestStore) Dashboard(ctx context.Context) (digest.Dashboard, error) {
	var result digest.Dashboard
	err := s.DB.Read.QueryRowContext(ctx, `SELECT coalesce(sum(item_count),0),count(output_message_id) FROM digest_buckets WHERE status='flushed'`).Scan(&result.RawItemCount, &result.OutputDeliveries)
	if result.OutputDeliveries > 0 {
		result.CompressionRatio = float64(result.RawItemCount) / float64(result.OutputDeliveries)
	}
	return result, err
}

const bucketSelect = `SELECT b.id,b.route_target_id,b.channel_id,c.name,coalesce(b.template_id,''),b.aggregation_key,b.status,coalesce(b.last_error,''),coalesce(b.output_message_id,''),b.window_start_ms,b.window_end_ms,b.item_count,b.stored_count,b.dropped_count,b.max_items,b.created_at_ms,b.updated_at_ms,coalesce((SELECT id FROM deliveries WHERE message_id=b.output_message_id LIMIT 1),'') FROM digest_buckets b JOIN channels c ON c.id=b.channel_id`

func scanBucket(row scanner) (digest.Bucket, error) {
	var item digest.Bucket
	var start, end, created, updated int64
	err := row.Scan(&item.ID, &item.RouteTargetID, &item.ChannelID, &item.ChannelName, &item.TemplateID, &item.AggregationKey, &item.Status, &item.LastError, &item.OutputMessageID, &start, &end, &item.ItemCount, &item.StoredCount, &item.DroppedCount, &item.MaxItems, &created, &updated, &item.OutputDeliveryID)
	item.WindowStart, item.WindowEnd, item.CreatedAt, item.UpdatedAt = fromMillis(start), fromMillis(end), fromMillis(created), fromMillis(updated)
	return item, err
}

func insertDigestAudit(ctx context.Context, tx *sql.Tx, actor digest.Actor, action, id string, summary map[string]any, now time.Time, actorType string) error {
	encoded, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?)`, AuditID(), actorType, nullString(actor.ID), action, "digest_bucket", id, nullString(actor.RequestID), nullString(actor.IPAddress), string(encoded), millis(now))
	return err
}
