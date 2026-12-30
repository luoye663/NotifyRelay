package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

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

type IngestStore struct {
	DB                   *Database
	MaxOpenDigestBuckets int
	Settings             func(context.Context) (management.Settings, error)
	Disk                 *operations.DiskMonitor
}

func (s IngestStore) DirectShortIDs(ctx context.Context, allowed []string) (map[string]string, error) {
	raw, err := json.Marshal(allowed)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT a.short_id, a.channel_id
        FROM `+s.DB.JSONEach()+`(?) ids JOIN channel_short_ids a ON a.channel_id=ids.value AND a.active=1`, string(raw))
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
	result := make([]routing.Target, 0, len(ids))
	for _, id := range ids {
		// 保留缺少模板或已归档的授权通道，以便接入层给出准确的配置错误。
		// Fake 原来没有内置模板，已有自定义模板仍优先于新增的兜底模板。
		row := s.DB.Read.QueryRowContext(ctx, `SELECT c.id,c.name,c.provider_type,c.config_json,c.config_version,c.max_attempts,c.enabled,c.archived_at_ms,
            coalesce(mt.id,''),coalesce(mt.format,''),coalesce(mt.subject_template,''),coalesce(mt.title_template,''),
            coalesce(mt.body_template,''),coalesce(mt.extra_template_json,'{}'),coalesce(mt.variable_definitions_json,'[]'),coalesce(mt.version,0)
            FROM channels c LEFT JOIN message_templates mt ON mt.id=(
                SELECT id FROM message_templates WHERE provider_type=c.provider_type AND enabled=1 AND archived_at_ms IS NULL
                ORDER BY id='builtin.fake.text',is_builtin DESC,created_at_ms,id LIMIT 1
            ) WHERE c.id=?`, id)
		var target routing.Target
		var archived sql.NullInt64
		var extra, definitions string
		if err := row.Scan(&target.Channel.ID, &target.Channel.Name, &target.Channel.ProviderType, &target.Channel.ConfigJSON, &target.Channel.ConfigVersion,
			&target.Channel.MaxAttempts, &target.Channel.Enabled, &archived, &target.Template.ID, &target.Template.Draft.Format, &target.Template.Draft.SubjectTemplate,
			&target.Template.Draft.TitleTemplate, &target.Template.Draft.BodyTemplate, &extra, &definitions, &target.Template.Version); errors.Is(err, sql.ErrNoRows) {
			return nil, ingest.ErrPermission
		} else if err != nil {
			return nil, err
		}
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
		result = append(result, target)
	}
	return result, nil
}

func (s IngestStore) Protected(ctx context.Context, immediate bool) error {
	settings := management.Settings{MaxPendingDeliveries: maxPendingDeliveries, MaxDatabaseBytes: maxDatabaseBytes, MinFreeDiskBytes: 2 << 30, MinFreeDiskPercent: 10}
	if s.Settings != nil {
		value, err := s.Settings(ctx)
		if err != nil {
			return err
		}
		settings = value
	}
	if s.Disk != nil {
		protection := operations.EvaluateStorage(s.Disk.Snapshot(), settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent)
		if protection.Critical {
			return ingest.ErrProtected
		}
	}
	return nil
}

func (s IngestStore) Persist(ctx context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	results := make([]ingest.Result, len(commands))
	settings, settingsErr := s.ingestSettings(ctx)
	if settingsErr != nil {
		for index := range results {
			results[index].Err = settingsErr
		}
		return results
	}
	err := s.DB.scopedTx(ctx, ingestScope, func(tx *sql.Tx) error {
		statements, err := s.prepareIngestStatements(ctx, tx)
		if err != nil {
			return err
		}
		defer statements.close()
		for index, command := range commands {
			if command.Err != nil {
				results[index].Err = command.Err
				continue
			}
			savepoint := fmt.Sprintf("command_%d", index)
			if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
				return err
			}
			result, err := persistCommand(ctx, tx, statements, command, settings.MaxOpenDigestBuckets, settings.MaxPendingDeliveries)
			if err != nil {
				// PostgreSQL 语句失败后必须先恢复保存点；恢复失败时整批回滚，避免误报成功。
				if _, e := tx.ExecContext(ctx, "ROLLBACK TO "+savepoint); e != nil {
					return errors.Join(err, e)
				}
				if _, e := tx.ExecContext(ctx, "RELEASE "+savepoint); e != nil {
					return errors.Join(err, e)
				}
				// PostgreSQL 回滚保存点时也释放本条命令取得的通道行锁，下一条需重新检查。
				if s.DB.Postgres() {
					clear(statements.enabled)
				}
				results[index].Err = err
				continue
			}
			if _, err = tx.ExecContext(ctx, "RELEASE "+savepoint); err != nil {
				return err
			}
			results[index] = result
		}
		return nil
	})
	if err != nil {
		for index := range results {
			results[index] = ingest.Result{Err: err}
		}
	}
	return results
}

const deliveryInsert = `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id) VALUES `
const deliveryRow = `(?,?,?,?,'normal',?,?,?,?, 'pending',?,?,?,?,?,?,?,(SELECT id FROM retry_policies WHERE active=1))`
const deliveryGroup = 20
const deliveryArgs = 15

type ingestStatements struct {
	db                                *Database
	counter, message, delivery, group *sql.Stmt
	enabled                           map[string]bool
}

func (s IngestStore) prepareIngestStatements(ctx context.Context, tx *sql.Tx) (*ingestStatements, error) {
	// 同一写事务内通道状态不变，下一批事务重新查询。
	result := &ingestStatements{db: s.DB, enabled: make(map[string]bool)}
	var err error
	if result.counter, err = tx.PrepareContext(ctx, `SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`); err == nil {
		result.message, err = tx.PrepareContext(ctx, `INSERT INTO messages(id,api_token_id,token_name_snapshot,caller_ip,request_id,source,group_key,route_key,idempotency_key,idempotency_hash,title,content,content_format,level,url,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`)
	}
	if err == nil {
		result.delivery, err = tx.PrepareContext(ctx, deliveryInsert+deliveryRow)
	}
	if err != nil {
		result.close()
		return nil, err
	}
	return result, nil
}

func (s *ingestStatements) close() {
	if s == nil {
		return
	}
	if s.counter != nil {
		_ = s.counter.Close()
	}
	if s.message != nil {
		_ = s.message.Close()
	}
	if s.group != nil {
		_ = s.group.Close()
	}
	if s.delivery != nil {
		_ = s.delivery.Close()
	}
}

func (s IngestStore) ingestSettings(ctx context.Context) (management.Settings, error) {
	result := management.Settings{MaxPendingDeliveries: maxPendingDeliveries, MaxOpenDigestBuckets: DefaultMaxOpenDigestBuckets}
	if s.Settings != nil {
		value, err := s.Settings(ctx)
		if err != nil {
			return management.Settings{}, err
		}
		if value.MaxPendingDeliveries > 0 {
			result.MaxPendingDeliveries = value.MaxPendingDeliveries
		}
		if value.MaxOpenDigestBuckets > 0 {
			result.MaxOpenDigestBuckets = value.MaxOpenDigestBuckets
		}
	}
	if s.MaxOpenDigestBuckets > 0 {
		result.MaxOpenDigestBuckets = s.MaxOpenDigestBuckets
	}
	return result, nil
}

func persistCommand(ctx context.Context, tx *sql.Tx, statements *ingestStatements, command ingest.PreparedCommand, openBucketLimit, maxPending int) (ingest.Result, error) {
	result := ingest.Result{Messages: make([]ingest.MessageResult, 0, len(command.Messages))}
	var pending int
	if err := statements.counter.QueryRowContext(ctx).Scan(&pending); err != nil {
		return ingest.Result{}, err
	}
	// 合并同一命令内的投递插入，减少交替写消息全文索引和投递表的开销。
	// 不跨越保存点或幂等查询，重复请求回查时必须能看到已创建的投递。
	var buffered []any
	flush := func() error {
		if len(buffered) == deliveryGroup*deliveryArgs {
			if statements.group == nil {
				query := deliveryInsert + valueRows(deliveryRow, deliveryGroup)
				stmt, err := tx.PrepareContext(ctx, query)
				if err != nil {
					return err
				}
				statements.group = stmt
			}
			if _, err := statements.group.ExecContext(ctx, buffered...); err != nil {
				return err
			}
		} else {
			for i := 0; i < len(buffered); i += deliveryArgs {
				if _, err := statements.delivery.ExecContext(ctx, buffered[i:i+deliveryArgs]...); err != nil {
					return err
				}
			}
		}
		buffered = buffered[:0]
		return nil
	}
	for _, message := range command.Messages {
		if message.Input.IdempotencyKey != "" {
			if err := flush(); err != nil {
				return ingest.Result{}, err
			}
			var id, hash, status string
			err := tx.QueryRowContext(ctx, `SELECT id,idempotency_hash,status FROM messages WHERE api_token_id=? AND idempotency_key=?`, command.Auth.ID, message.Input.IdempotencyKey).Scan(&id, &hash, &status)
			if err == nil {
				if hash != message.Input.IdempotencyHash {
					return ingest.Result{}, ingest.ErrIdempotencyConflict
				}
				var deliveries, digests int
				if err = tx.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM deliveries WHERE message_id=?),(SELECT count(*) FROM message_digest_targets WHERE message_id=?)`, id, id).Scan(&deliveries, &digests); err != nil {
					return ingest.Result{}, err
				}
				result.Messages = append(result.Messages, ingest.MessageResult{MessageID: id, Status: status, DeliveryCount: deliveries, DigestTargetCount: digests, Deduplicated: true})
				continue
			} else if !errors.Is(err, sql.ErrNoRows) {
				return ingest.Result{}, err
			}
		}
		if err := filterDisabledTargets(ctx, tx, statements, &message, command.Auth.RejectIfNoRoute); err != nil {
			return ingest.Result{}, err
		}
		if pending+len(message.Deliveries) > maxPending {
			return ingest.Result{}, ingest.ErrProtected
		}
		pending += len(message.Deliveries)
		tags, _ := json.Marshal(message.Input.Tags)
		metadata, _ := json.Marshal(message.Input.Metadata)
		matched, _ := json.Marshal(message.MatchedRules)
		_, err := statements.message.ExecContext(ctx, message.ID, command.Auth.ID, command.Auth.Name, command.CallerIP, message.RequestID, message.Input.Source, message.Input.GroupKey, message.Input.RouteKey, nullString(message.Input.IdempotencyKey), nullString(message.Input.IdempotencyHash), message.Input.Title, message.Input.Content, message.Input.ContentFormat, message.Input.Level, message.Input.URL, string(tags), string(metadata), string(matched), message.Status, millis(message.Input.Scheduled), nullableMillis(message.Input.ExpiresAt), millis(message.Input.Created), millis(message.Input.Created))
		if err != nil {
			return ingest.Result{}, err
		}
		for _, delivery := range message.Deliveries {
			target := delivery.Target
			if buffered == nil {
				buffered = make([]any, 0, min(deliveryGroup, len(command.Messages))*deliveryArgs)
			}
			buffered = append(buffered, delivery.ID, message.ID, target.ChannelID, target.TemplateID, target.Channel.Name, target.Channel.ProviderType, target.Channel.ConfigVersion, target.Template.Version, target.DeliveryPriority, delivery.PayloadJSON, delivery.PayloadHash, delivery.MaxAttempts, millis(message.Input.Scheduled), millis(message.Input.Created), millis(message.Input.Created))
			if len(buffered) == deliveryGroup*deliveryArgs {
				if err := flush(); err != nil {
					return ingest.Result{}, err
				}
			}
		}
		for _, digest := range message.Digests {
			target := digest.Target
			var bucketID string
			var status string
			var windowEnd int64
			var itemCount, stored, maxItems int
			err = tx.QueryRowContext(ctx, `SELECT id,status,window_end_ms,item_count,stored_count,max_items FROM digest_buckets WHERE route_target_id=? AND aggregation_key=? AND window_start_ms=?`+statements.db.forUpdate(), target.ID, digest.AggregationKey, millis(digest.WindowStart)).Scan(&bucketID, &status, &windowEnd, &itemCount, &stored, &maxItems)
			if errors.Is(err, sql.ErrNoRows) {
				windowEnd = millis(digest.WindowEnd)
				if millis(message.Input.Created) >= windowEnd {
					return ingest.Result{}, ingest.ErrDigestWindowClosed
				}
				var open int
				if err = tx.QueryRowContext(ctx, `SELECT count(*) FROM digest_buckets WHERE status='open'`).Scan(&open); err != nil {
					return ingest.Result{}, err
				}
				if open >= openBucketLimit {
					return ingest.Result{}, ingest.ErrProtected
				}
				bucketID, status, itemCount, stored, maxItems = digest.ID, "open", 0, 0, target.AggregateMaxItems
				_, err = tx.ExecContext(ctx, `INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,item_count,stored_count,dropped_count,max_items,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,'open',0,0,0,?,?,?)`, bucketID, target.ID, target.ChannelID, target.TemplateID, digest.AggregationKey, millis(digest.WindowStart), millis(digest.WindowEnd), maxItems, millis(message.Input.Created), millis(message.Input.Created))
			} else if err != nil {
				return ingest.Result{}, err
			}
			if err != nil {
				return ingest.Result{}, err
			}
			if status != "open" || millis(message.Input.Created) >= windowEnd {
				return ingest.Result{}, ingest.ErrDigestWindowClosed
			}
			itemCount++
			if _, err = tx.ExecContext(ctx, `INSERT INTO message_digest_targets(message_id,bucket_id,route_target_id,created_at_ms) VALUES(?,?,?,?)`, message.ID, bucketID, target.ID, millis(message.Input.Created)); err != nil {
				return ingest.Result{}, err
			}
			if stored < maxItems {
				_, err = tx.ExecContext(ctx, `INSERT INTO digest_bucket_items(bucket_id,message_id,sequence_no,created_at_ms) VALUES(?,?,?,?)`, bucketID, message.ID, itemCount, millis(message.Input.Created))
				if err != nil {
					return ingest.Result{}, err
				}
				_, err = tx.ExecContext(ctx, `UPDATE digest_buckets SET item_count=?,stored_count=stored_count+1,updated_at_ms=? WHERE id=? AND status='open'`, itemCount, millis(message.Input.Created), bucketID)
			} else if target.AggregateOverflow == "drop_oldest_sample" {
				_, err = tx.ExecContext(ctx, `DELETE FROM digest_bucket_items WHERE bucket_id=? AND sequence_no=(SELECT min(sequence_no) FROM digest_bucket_items WHERE bucket_id=?)`, bucketID, bucketID)
				if err == nil {
					_, err = tx.ExecContext(ctx, `INSERT INTO digest_bucket_items(bucket_id,message_id,sequence_no,created_at_ms) VALUES(?,?,?,?)`, bucketID, message.ID, itemCount, millis(message.Input.Created))
				}
				if err == nil {
					_, err = tx.ExecContext(ctx, `UPDATE digest_buckets SET item_count=?,dropped_count=dropped_count+1,updated_at_ms=? WHERE id=? AND status='open'`, itemCount, millis(message.Input.Created), bucketID)
				}
			} else {
				_, err = tx.ExecContext(ctx, `UPDATE digest_buckets SET item_count=?,dropped_count=dropped_count+1,updated_at_ms=? WHERE id=? AND status='open'`, itemCount, millis(message.Input.Created), bucketID)
			}
			if err != nil {
				return ingest.Result{}, err
			}
		}
		result.Messages = append(result.Messages, ingest.MessageResult{MessageID: message.ID, Status: message.Status, DeliveryCount: len(message.Deliveries), DigestTargetCount: len(message.Digests)})
	}
	if err := flush(); err != nil {
		return ingest.Result{}, err
	}
	return result, nil
}

func filterDisabledTargets(ctx context.Context, tx *sql.Tx, statements *ingestStatements, message *ingest.PreparedMessage, rejectIfNoRoute bool) error {
	check := func(target routing.Target) (bool, error) {
		value, exists := statements.enabled[target.ChannelID]
		if !exists {
			var flag int
			err := tx.QueryRowContext(ctx, `SELECT enabled FROM channels WHERE id=? AND archived_at_ms IS NULL`+statements.db.forShare(), target.ChannelID).Scan(&flag)
			if errors.Is(err, sql.ErrNoRows) {
				value = false
			} else if err != nil {
				return false, err
			} else {
				value = flag == 1
			}
			statements.enabled[target.ChannelID] = value
		}
		if !value && target.Direct {
			return false, ingest.ErrChannelDisabled
		}
		return value, nil
	}
	deliveries := message.Deliveries[:0]
	for _, delivery := range message.Deliveries {
		keep, err := check(delivery.Target)
		if err != nil {
			return err
		}
		if keep {
			deliveries = append(deliveries, delivery)
		}
	}
	message.Deliveries = deliveries
	digests := message.Digests[:0]
	for _, digest := range message.Digests {
		keep, err := check(digest.Target)
		if err != nil {
			return err
		}
		if keep {
			digests = append(digests, digest)
		}
	}
	message.Digests = digests
	switch {
	case len(deliveries) > 0:
		message.Status = "routed"
	case len(digests) > 0:
		message.Status = "aggregated"
	case rejectIfNoRoute:
		return ingest.ErrNoRoute
	default:
		message.Status = "no_route"
	}
	return nil
}

func (s IngestStore) Status(ctx context.Context, tokenID, messageID string) (ingest.MessageStatus, error) {
	var result ingest.MessageStatus
	var created, updated int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT m.id,m.status,m.created_at_ms,m.updated_at_ms,(SELECT count(*) FROM deliveries d WHERE d.message_id=m.id),(SELECT count(*) FROM message_digest_targets i WHERE i.message_id=m.id) FROM messages m WHERE m.id=? AND m.api_token_id=?`, messageID, tokenID).Scan(&result.MessageID, &result.Status, &created, &updated, &result.DeliveryCount, &result.DigestTargetCount)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ingest.ErrNotFound
	}
	if err != nil {
		return result, err
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT status, count(*) FROM deliveries WHERE message_id=? GROUP BY status`, messageID)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var status string
		var count int
		if err := rows.Scan(&status, &count); err != nil {
			return result, err
		}
		switch status {
		case "pending":
			result.DeliverySummary.Pending = count
		case "processing":
			result.DeliverySummary.Processing = count
		case "retry":
			result.DeliverySummary.Retry = count
		case "succeeded":
			result.DeliverySummary.Succeeded = count
		case "dead":
			result.DeliverySummary.Dead = count
		case "cancelled":
			result.DeliverySummary.Cancelled = count
		case "skipped":
			result.DeliverySummary.Skipped = count
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	result.CreatedAt, result.UpdatedAt = fromMillis(created), fromMillis(updated)
	return result, nil
}
