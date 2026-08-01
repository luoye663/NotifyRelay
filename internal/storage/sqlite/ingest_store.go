package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/yourname/notifyrelay/internal/ingest"
	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/operations"
	"github.com/yourname/notifyrelay/internal/routing"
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

func (s IngestStore) DirectTargets(ctx context.Context, ids []string) ([]routing.Target, error) {
	result := make([]routing.Target, 0, len(ids))
	for _, id := range ids {
		row := s.DB.Read.QueryRowContext(ctx, `SELECT c.id,c.name,c.provider_type,c.config_json,c.config_version,c.max_attempts,c.archived_at_ms,mt.id,mt.provider_type,mt.format,coalesce(mt.subject_template,''),coalesce(mt.title_template,''),mt.body_template,mt.extra_template_json,mt.version,mt.enabled,mt.archived_at_ms FROM channels c JOIN message_templates mt ON mt.id=(SELECT id FROM message_templates WHERE provider_type=c.provider_type AND enabled=1 AND archived_at_ms IS NULL ORDER BY is_builtin DESC,created_at_ms,id LIMIT 1) WHERE c.id=? AND c.archived_at_ms IS NULL`, id)
		var target routing.Target
		var archived, templateArchived sql.NullInt64
		var extra string
		var templateEnabled int
		if err := row.Scan(&target.Channel.ID, &target.Channel.Name, &target.Channel.ProviderType, &target.Channel.ConfigJSON, &target.Channel.ConfigVersion, &target.Channel.MaxAttempts, &archived, &target.Template.ID, &target.Template.ProviderType, &target.Template.Draft.Format, &target.Template.Draft.SubjectTemplate, &target.Template.Draft.TitleTemplate, &target.Template.Draft.BodyTemplate, &extra, &target.Template.Version, &templateEnabled, &templateArchived); errors.Is(err, sql.ErrNoRows) {
			continue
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
		target.Template.Enabled = templateEnabled == 1
		target.Template.Archived = templateArchived.Valid
		target.Template.Draft.ExtraTemplateFields = map[string]string{}
		if err := json.Unmarshal([]byte(extra), &target.Template.Draft.ExtraTemplateFields); err != nil {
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
	var pending int
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`).Scan(&pending); err != nil {
		return err
	}
	if immediate && pending >= settings.MaxPendingDeliveries {
		return ingest.ErrProtected
	}
	if s.Disk != nil {
		disk := s.Disk.Snapshot()
		if disk.DatabaseBytes+disk.WALBytes >= settings.MaxDatabaseBytes || operations.DiskCritical(disk, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent) {
			return ingest.ErrProtected
		}
	}
	return nil
}

func (s IngestStore) Persist(ctx context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	results := make([]ingest.Result, len(commands))
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		for index, command := range commands {
			if command.Err != nil {
				results[index].Err = command.Err
				continue
			}
			savepoint := fmt.Sprintf("command_%d", index)
			if _, err := tx.ExecContext(ctx, "SAVEPOINT "+savepoint); err != nil {
				return err
			}
			result, err := persistCommand(ctx, tx, command, s.openBucketLimit())
			if err != nil {
				_, _ = tx.ExecContext(ctx, "ROLLBACK TO "+savepoint)
				_, _ = tx.ExecContext(ctx, "RELEASE "+savepoint)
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

func (s IngestStore) openBucketLimit() int {
	if s.Settings != nil {
		if value, err := s.Settings(context.Background()); err == nil && value.MaxOpenDigestBuckets > 0 {
			return value.MaxOpenDigestBuckets
		}
	}
	if s.MaxOpenDigestBuckets > 0 {
		return s.MaxOpenDigestBuckets
	}
	return DefaultMaxOpenDigestBuckets
}

func persistCommand(ctx context.Context, tx *sql.Tx, command ingest.PreparedCommand, openBucketLimit int) (ingest.Result, error) {
	result := ingest.Result{Messages: make([]ingest.MessageResult, 0, len(command.Messages))}
	for _, message := range command.Messages {
		if message.Input.IdempotencyKey != "" {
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
		tags, _ := json.Marshal(message.Input.Tags)
		metadata, _ := json.Marshal(message.Input.Metadata)
		matched, _ := json.Marshal(message.MatchedRules)
		_, err := tx.ExecContext(ctx, `INSERT INTO messages(id,api_token_id,request_id,source,route_key,idempotency_key,idempotency_hash,title,content,content_format,level,url,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, message.ID, command.Auth.ID, message.RequestID, message.Input.Source, message.Input.RouteKey, nullString(message.Input.IdempotencyKey), nullString(message.Input.IdempotencyHash), message.Input.Title, message.Input.Content, message.Input.ContentFormat, message.Input.Level, message.Input.URL, string(tags), string(metadata), string(matched), message.Status, millis(message.Input.Scheduled), nullableMillis(message.Input.ExpiresAt), millis(message.Input.Created), millis(message.Input.Created))
		if err != nil {
			return ingest.Result{}, err
		}
		for _, delivery := range message.Deliveries {
			target := delivery.Target
			_, err = tx.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,'normal',?,?,?,?, 'pending',?,?,?,?,?,?,?)`, delivery.ID, message.ID, target.ChannelID, target.TemplateID, target.Channel.Name, target.Channel.ProviderType, target.Channel.ConfigVersion, target.Template.Version, target.DeliveryPriority, delivery.PayloadJSON, delivery.PayloadHash, delivery.MaxAttempts, millis(message.Input.Scheduled), millis(message.Input.Created), millis(message.Input.Created))
			if err != nil {
				return ingest.Result{}, err
			}
		}
		for _, digest := range message.Digests {
			target := digest.Target
			var bucketID string
			var status string
			var windowEnd int64
			var itemCount, stored, maxItems int
			err = tx.QueryRowContext(ctx, `SELECT id,status,window_end_ms,item_count,stored_count,max_items FROM digest_buckets WHERE route_target_id=? AND aggregation_key=? AND window_start_ms=?`, target.ID, digest.AggregationKey, millis(digest.WindowStart)).Scan(&bucketID, &status, &windowEnd, &itemCount, &stored, &maxItems)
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
	return result, nil
}

func (s IngestStore) Status(ctx context.Context, tokenID, messageID string) (ingest.MessageStatus, error) {
	var result ingest.MessageStatus
	var created, updated int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT m.id,m.status,m.created_at_ms,m.updated_at_ms,(SELECT count(*) FROM deliveries d WHERE d.message_id=m.id),(SELECT count(*) FROM message_digest_targets i WHERE i.message_id=m.id) FROM messages m WHERE m.id=? AND m.api_token_id=?`, messageID, tokenID).Scan(&result.MessageID, &result.Status, &created, &updated, &result.DeliveryCount, &result.DigestTargetCount)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ingest.ErrValidation
	}
	result.CreatedAt, result.UpdatedAt = fromMillis(created), fromMillis(updated)
	return result, err
}
