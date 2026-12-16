package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

type QueueStore struct{ DB *Database }

func (s QueueStore) ListChannels(ctx context.Context) ([]queue.Channel, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT c.id,c.provider_type,c.enabled,c.config_json,c.rate_per_second,c.burst,c.max_concurrency,c.timeout_ms,coalesce(cs.cipher_version,0),cs.nonce,cs.ciphertext,c.consecutive_failures FROM channels c LEFT JOIN channel_secrets cs ON cs.channel_id=c.id WHERE c.archived_at_ms IS NULL ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []queue.Channel{}
	for rows.Next() {
		var item queue.Channel
		var enabled int
		if err := rows.Scan(&item.ID, &item.ProviderType, &enabled, &item.ConfigJSON, &item.RatePerSecond, &item.Burst, &item.MaxConcurrency, &item.TimeoutMS, &item.CipherVersion, &item.Nonce, &item.Ciphertext, &item.ConsecutiveFailures); err != nil {
			return nil, err
		}
		item.Enabled = enabled == 1
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s QueueStore) ClaimDue(ctx context.Context, channelID, owner string, limit int, now, leaseUntil time.Time) ([]queue.ClaimedDelivery, error) {
	items := []queue.ClaimedDelivery{}
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if err := cancelExpired(ctx, tx, channelID, millis(now)); err != nil {
			return err
		}
		var enabled bool
		if err := tx.QueryRowContext(ctx, `SELECT enabled FROM channels WHERE id=? AND archived_at_ms IS NULL AND (blocked_until_ms IS NULL OR blocked_until_ms<=?)`, channelID, millis(now)).Scan(&enabled); errors.Is(err, sql.ErrNoRows) {
			return nil
		} else if err != nil {
			return err
		}
		due := `SELECT d.id FROM deliveries d INDEXED BY idx_deliveries_channel_due WHERE d.channel_id=? AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)) ORDER BY d.priority DESC,d.available_at_ms,d.created_at_ms LIMIT ?`
		if !enabled {
			due = `SELECT d.id FROM deliveries d INDEXED BY idx_deliveries_test_due WHERE d.channel_id=? AND d.kind='test' AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)) ORDER BY d.priority DESC,d.available_at_ms,d.created_at_ms LIMIT ?`
		}
		rows, err := tx.QueryContext(ctx, `UPDATE deliveries SET status='processing',attempt_count=attempt_count+1,lease_owner=?,lease_token=lower(hex(randomblob(16))),lease_until_ms=?,first_attempt_at_ms=coalesce(first_attempt_at_ms,?),updated_at_ms=? WHERE id IN (`+due+`) RETURNING id,message_id,channel_id,kind,provider_type_snapshot,rendered_payload_json,lease_token,attempt_count,max_attempts,lease_until_ms,first_attempt_at_ms,retry_policy_id`, owner, millis(leaseUntil), millis(now), millis(now), channelID, millis(now), millis(now), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			var item queue.ClaimedDelivery
			var lease, started int64
			if err := rows.Scan(&item.ID, &item.MessageID, &item.ChannelID, &item.Kind, &item.ProviderType, &item.PayloadJSON, &item.LeaseToken, &item.AttemptNo, &item.MaxAttempts, &lease, &started, &item.RetryPolicyID); err != nil {
				return err
			}
			item.LeaseUntil, item.StartedAt = fromMillis(lease), fromMillis(started)
			items = append(items, item)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
		policies := map[string]retrypolicy.Policy{}
		for index := range items {
			policy, exists := policies[items[index].RetryPolicyID]
			if !exists {
				var raw string
				if err := tx.QueryRowContext(ctx, `SELECT policy_json FROM retry_policies WHERE id=?`, items[index].RetryPolicyID).Scan(&raw); err != nil {
					return err
				}
				if err := json.Unmarshal([]byte(raw), &policy); err != nil {
					return err
				}
				if err := policy.Validate(); err != nil {
					return err
				}
				policies[items[index].RetryPolicyID] = policy
			}
			items[index].RetryPolicy = policy
		}
		for _, item := range items {
			attemptID := fmt.Sprintf("%s:%d", item.ID, item.AttemptNo)
			if _, err := tx.ExecContext(ctx, `INSERT INTO delivery_attempts(id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms) VALUES(?,?,?,?,?,'running',?)`, attemptID, item.ID, item.AttemptNo, item.LeaseToken, millis(item.StartedAt), millis(item.StartedAt)); err != nil {
				return err
			}
		}
		return nil
	})
	return items, err
}

func (s QueueStore) NextWake(ctx context.Context, channelID string, now time.Time) (time.Time, bool, error) {
	var enabled bool
	var blocked sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT enabled,blocked_until_ms FROM channels WHERE id=? AND archived_at_ms IS NULL`, channelID).Scan(&enabled, &blocked); errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	} else if err != nil {
		return time.Time{}, false, err
	}
	dueQuery := `SELECT min(d.available_at_ms) FROM deliveries d INDEXED BY idx_deliveries_channel_due WHERE d.channel_id=? AND d.status IN ('pending','retry') AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))`
	if !enabled {
		dueQuery = `SELECT min(d.available_at_ms) FROM deliveries d INDEXED BY idx_deliveries_test_due WHERE d.channel_id=? AND d.kind='test' AND d.status IN ('pending','retry') AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))`
	}
	var due, expiry sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, dueQuery, channelID, millis(now)).Scan(&due); err != nil {
		return time.Time{}, false, err
	}
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(m.expires_at_ms) FROM messages m INDEXED BY idx_messages_expires CROSS JOIN deliveries d ON d.message_id=m.id WHERE m.expires_at_ms IS NOT NULL AND d.channel_id=? AND d.status IN ('pending','retry')`, channelID).Scan(&expiry); err != nil {
		return time.Time{}, false, err
	}
	var next time.Time
	if due.Valid {
		dueMS := due.Int64
		if blocked.Valid && blocked.Int64 > dueMS {
			dueMS = blocked.Int64
		}
		next = fromMillis(dueMS)
	}
	if expiry.Valid {
		value := fromMillis(expiry.Int64)
		if next.IsZero() || value.Before(next) {
			next = value
		}
	}
	return next, !next.IsZero(), nil
}

func (s QueueStore) DiscoverDue(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT DISTINCT channel_id FROM (
SELECT d.channel_id FROM deliveries d INDEXED BY idx_deliveries_due JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND c.enabled=1 AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)
UNION ALL
SELECT d.channel_id FROM deliveries d INDEXED BY idx_deliveries_test_due JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.kind='test' AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)
UNION ALL
SELECT d.channel_id FROM messages m INDEXED BY idx_messages_expires CROSS JOIN deliveries d ON d.message_id=m.id JOIN channels c ON c.id=d.channel_id
WHERE c.archived_at_ms IS NULL AND m.expires_at_ms<=? AND d.status IN ('pending','retry'))`, millis(now), millis(now), millis(now), millis(now), millis(now), millis(now), millis(now))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

func (s QueueStore) NextLeaseExpiry(ctx context.Context) (time.Time, bool, error) {
	var value sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(lease_until_ms) FROM deliveries INDEXED BY idx_deliveries_lease WHERE status='processing'`).Scan(&value); err != nil {
		return time.Time{}, false, err
	}
	if !value.Valid {
		return time.Time{}, false, nil
	}
	return fromMillis(value.Int64), true, nil
}

func (s QueueStore) Complete(ctx context.Context, item queue.Completion) (bool, error) {
	updated := false
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		status := "dead"
		if item.Outcome == "success" {
			status = "succeeded"
		} else if item.Outcome == "retry" {
			status = "retry"
		}
		var available any
		if status == "retry" {
			available = millis(item.AvailableAt)
		}
		var deliveryErrorCode, deliveryErrorMessage string
		if status != "succeeded" {
			deliveryErrorCode = item.ErrorCode
			deliveryErrorMessage = safeError(item.ErrorMessage)
		}
		result, err := tx.ExecContext(ctx, `UPDATE deliveries SET status=?,available_at_ms=coalesce(?,available_at_ms),lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,completed_at_ms=CASE WHEN ? IN ('succeeded','dead') THEN ? ELSE NULL END,provider_message_id=nullif(?,''),last_error_code=nullif(?,''),last_error_message=nullif(?,''),last_http_status=nullif(?,0),updated_at_ms=? WHERE id=? AND status='processing' AND lease_token=?`, status, available, status, millis(item.FinishedAt), item.ProviderMessageID, deliveryErrorCode, deliveryErrorMessage, item.HTTPStatus, millis(item.FinishedAt), item.DeliveryID, item.LeaseToken)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return nil
		}
		updated = true
		var started int64
		if err := tx.QueryRowContext(ctx, `SELECT started_at_ms FROM delivery_attempts WHERE delivery_id=? AND lease_token=? AND outcome='running'`, item.DeliveryID, item.LeaseToken).Scan(&started); err != nil {
			return err
		}
		duration := millis(item.FinishedAt) - started
		var retryAfter any
		if !item.RetryAfter.IsZero() {
			retryAfter = millis(item.RetryAfter)
		}
		_, err = tx.ExecContext(ctx, `UPDATE delivery_attempts SET finished_at_ms=?,duration_ms=?,outcome=?,retryable=?,retry_after_ms=?,http_status=nullif(?,0),provider_code=nullif(?,''),provider_message_id=nullif(?,''),error_message=nullif(?,''),response_excerpt=nullif(?, '') WHERE delivery_id=? AND lease_token=? AND outcome='running'`, millis(item.FinishedAt), duration, item.Outcome, boolInt(item.Retryable), retryAfter, item.HTTPStatus, item.ErrorCode, item.ProviderMessageID, safeError(item.ErrorMessage), safeExcerpt(item.ResponseExcerpt), item.DeliveryID, item.LeaseToken)
		if err != nil {
			return err
		}
		if item.Outcome == "success" {
			if item.PersistHealth {
				_, err = tx.ExecContext(ctx, `UPDATE channels SET health_status='healthy',consecutive_failures=0,blocked_until_ms=NULL,last_success_at_ms=?,last_error_code=NULL,last_error_message=NULL,updated_at_ms=? WHERE id=?`, millis(item.FinishedAt), millis(item.FinishedAt), item.ChannelID)
			}
		} else {
			var blocked any
			if !item.BlockedUntil.IsZero() {
				blocked = millis(item.BlockedUntil)
			}
			_, err = tx.ExecContext(ctx, `UPDATE channels SET health_status=?,consecutive_failures=?,blocked_until_ms=CASE WHEN ? IS NULL THEN blocked_until_ms WHEN blocked_until_ms IS NULL OR blocked_until_ms<? THEN ? ELSE blocked_until_ms END,last_error_at_ms=?,last_error_code=nullif(?,''),last_error_message=nullif(?,''),updated_at_ms=? WHERE id=?`, item.HealthStatus, item.ConsecutiveFailures, blocked, blocked, blocked, millis(item.FinishedAt), item.ErrorCode, safeError(item.ErrorMessage), millis(item.FinishedAt), item.ChannelID)
		}
		if err != nil {
			return err
		}
		return reconcileMessage(ctx, tx, item.DeliveryID, millis(item.FinishedAt))
	})
	return updated, err
}

func (s QueueStore) RecoverExpired(ctx context.Context, now time.Time, limit int, backoff func(int, retrypolicy.Policy) time.Duration) (int, error) {
	count := 0
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT d.id,d.attempt_count,d.max_attempts,d.lease_token,CASE WHEN m.expires_at_ms IS NOT NULL AND m.expires_at_ms<=? THEN 1 ELSE 0 END,rp.policy_json FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN retry_policies rp ON rp.id=d.retry_policy_id WHERE d.status='processing' AND d.lease_until_ms<? ORDER BY d.lease_until_ms LIMIT ?`, millis(now), millis(now), limit)
		if err != nil {
			return err
		}
		defer rows.Close()
		type expired struct {
			id, token    string
			attempt, max int
			expired      bool
			policy       retrypolicy.Policy
		}
		items := []expired{}
		for rows.Next() {
			var i expired
			var raw string
			if err := rows.Scan(&i.id, &i.attempt, &i.max, &i.token, &i.expired, &raw); err != nil {
				return err
			}
			if err := json.Unmarshal([]byte(raw), &i.policy); err != nil {
				return err
			}
			if err := i.policy.Validate(); err != nil {
				return err
			}
			items = append(items, i)
		}
		if err := rows.Err(); err != nil {
			return err
		}
		for _, i := range items {
			status := "retry"
			available := millis(now.Add(backoff(i.attempt, i.policy)))
			var completed any
			errorCode, errorMessage := "LEASE_EXPIRED", "delivery lease expired"
			if i.expired {
				status, available, completed = "cancelled", millis(now), millis(now)
				errorCode, errorMessage = "MESSAGE_EXPIRED", "message expired"
			} else if i.attempt >= i.max {
				status = "dead"
				available = millis(now)
				completed = millis(now)
			}
			result, err := tx.ExecContext(ctx, `UPDATE deliveries SET status=?,available_at_ms=?,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,completed_at_ms=?,last_error_code=?,last_error_message=?,updated_at_ms=? WHERE id=? AND status='processing' AND lease_token=?`, status, available, completed, errorCode, errorMessage, millis(now), i.id, i.token)
			if err != nil {
				return err
			}
			affected, _ := result.RowsAffected()
			if affected == 0 {
				continue
			}
			count++
			_, err = tx.ExecContext(ctx, `UPDATE delivery_attempts SET finished_at_ms=?,duration_ms=?-started_at_ms,outcome='abandoned',retryable=1,error_message='delivery lease expired',provider_code='LEASE_EXPIRED' WHERE delivery_id=? AND lease_token=? AND outcome='running'`, millis(now), millis(now), i.id, i.token)
			if err != nil {
				return err
			}
			if err := reconcileMessage(ctx, tx, i.id, millis(now)); err != nil {
				return err
			}
		}
		return nil
	})
	return count, err
}

func (s QueueStore) List(ctx context.Context, options queue.ListOptions) (queue.Page, error) {
	where, args := []string{"1=1"}, []any{}
	if options.Dead {
		where = append(where, "d.status='dead'")
	}
	for _, filter := range []struct{ column, value string }{{"d.status", options.Status}, {"d.channel_id", options.Channel}, {"d.provider_type_snapshot", options.Provider}, {"d.message_id", options.MessageID}} {
		if filter.value != "" {
			where, args = append(where, filter.column+"=?"), append(args, filter.value)
		}
	}
	if options.FromMS > 0 {
		where, args = append(where, "d.created_at_ms>=?"), append(args, options.FromMS)
	}
	if options.ToMS > 0 {
		where, args = append(where, "d.created_at_ms<=?"), append(args, options.ToMS)
	}
	if options.Cursor != nil {
		where, args = append(where, "(d.created_at_ms<? OR (d.created_at_ms=? AND d.id<?))"), append(args, options.Cursor.TimeMS, options.Cursor.TimeMS, options.Cursor.ID)
	}
	args = append(args, options.Limit+1)
	rows, err := s.DB.Read.QueryContext(ctx, deliverySelect+` WHERE `+strings.Join(where, " AND ")+` ORDER BY d.created_at_ms DESC,d.id DESC LIMIT ?`, args...)
	if err != nil {
		return queue.Page{}, err
	}
	defer rows.Close()
	items := []queue.Delivery{}
	for rows.Next() {
		item, err := scanDelivery(rows)
		if err != nil {
			return queue.Page{}, err
		}
		items = append(items, item)
	}
	if err := rows.Err(); err != nil {
		return queue.Page{}, err
	}
	page := queue.Page{Items: items}
	if len(items) > options.Limit {
		last := items[options.Limit-1]
		page.Items = items[:options.Limit]
		page.NextCursor = management.EncodeCursor(management.Cursor{TimeMS: last.CreatedAt.UnixMilli(), ID: last.ID})
	}
	return page, nil
}

func (s QueueStore) Get(ctx context.Context, id string) (queue.Delivery, error) {
	item, err := scanDelivery(s.DB.Read.QueryRowContext(ctx, deliverySelect+` WHERE d.id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, queue.ErrNotFound
	}
	if err != nil {
		return item, err
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id,attempt_no,started_at_ms,finished_at_ms,duration_ms,outcome,retryable,retry_after_ms,http_status,coalesce(provider_code,''),coalesce(provider_message_id,''),coalesce(error_message,''),coalesce(response_excerpt,'') FROM delivery_attempts WHERE delivery_id=? ORDER BY attempt_no`, id)
	if err != nil {
		return item, err
	}
	defer rows.Close()
	item.Attempts = []queue.Attempt{}
	for rows.Next() {
		var a queue.Attempt
		var started int64
		var finished, duration, retryAfter, httpStatus sql.NullInt64
		var retryable sql.NullBool
		if err := rows.Scan(&a.ID, &a.AttemptNo, &started, &finished, &duration, &a.Outcome, &retryable, &retryAfter, &httpStatus, &a.ProviderCode, &a.ProviderMessageID, &a.ErrorMessage, &a.ResponseExcerpt); err != nil {
			return item, err
		}
		a.StartedAt = fromMillis(started)
		a.FinishedAt = timePtr(finished)
		if duration.Valid {
			v := duration.Int64
			a.DurationMS = &v
		}
		if retryable.Valid {
			v := retryable.Bool
			a.Retryable = &v
		}
		if retryAfter.Valid {
			v := retryAfter.Int64
			a.RetryAfterMS = &v
		}
		if httpStatus.Valid {
			v := int(httpStatus.Int64)
			a.HTTPStatus = &v
		}
		item.Attempts = append(item.Attempts, a)
	}
	return item, rows.Err()
}

func (s QueueStore) Cancel(ctx context.Context, id string, actor queue.Actor, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return cancelOne(ctx, tx, id, actor, now) })
}
func (s QueueStore) RetryNow(ctx context.Context, id string, actor queue.Actor, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE deliveries SET status='retry',available_at_ms=?,completed_at_ms=NULL,updated_at_ms=? WHERE id=? AND status='retry'`, millis(now), millis(now), id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return stateError(ctx, tx, id)
		}
		if err := insertQueueAudit(ctx, tx, actor, "delivery.retry_now", id, map[string]any{}, now); err != nil {
			return err
		}
		return reconcileMessage(ctx, tx, id, millis(now))
	})
}
func (s QueueStore) Replay(ctx context.Context, id string, actor queue.Actor, now time.Time, newID string) (string, error) {
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return replayOne(ctx, tx, id, newID, actor, now) })
	return newID, err
}
func (s QueueStore) Batch(ctx context.Context, ids []string, replay bool, actor queue.Actor, now time.Time, newID func() (string, error)) ([]string, error) {
	created := []string{}
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		for _, id := range ids {
			if err := requireDead(ctx, tx, id); err != nil {
				return err
			}
		}
		for _, id := range ids {
			if replay {
				value, err := newID()
				if err != nil {
					return err
				}
				if err := replayOne(ctx, tx, id, value, actor, now); err != nil {
					return err
				}
				created = append(created, value)
			} else if err := cancelOne(ctx, tx, id, actor, now); err != nil {
				return err
			}
		}
		action := "dead_letter.cancel_batch"
		if replay {
			action = "dead_letter.replay_batch"
		}
		return insertQueueAudit(ctx, tx, actor, action, "", map[string]any{"delivery_ids": ids, "created_ids": created}, now)
	})
	return created, err
}

func requireDead(ctx context.Context, tx *sql.Tx, id string) error {
	var status string
	err := tx.QueryRowContext(ctx, `SELECT status FROM deliveries WHERE id=?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return queue.ErrNotFound
	}
	if err != nil {
		return err
	}
	if status != "dead" {
		return queue.ErrConflict
	}
	return nil
}

const deliverySelect = `SELECT d.id,d.message_id,d.channel_id,d.channel_name_snapshot,d.provider_type_snapshot,d.kind,d.status,coalesce(d.replay_of_delivery_id,''),d.priority,d.attempt_count,d.max_attempts,d.retry_policy_id,d.available_at_ms,d.lease_until_ms,d.first_attempt_at_ms,d.completed_at_ms,coalesce(d.provider_message_id,''),coalesce(d.last_error_code,''),coalesce(d.last_error_message,''),d.last_http_status,d.created_at_ms,d.updated_at_ms FROM deliveries d`

func scanDelivery(row scanner) (queue.Delivery, error) {
	var d queue.Delivery
	var available, created, updated int64
	var lease, first, completed, httpStatus sql.NullInt64
	err := row.Scan(&d.ID, &d.MessageID, &d.ChannelID, &d.ChannelName, &d.ProviderType, &d.Kind, &d.Status, &d.ReplayOfDeliveryID, &d.Priority, &d.AttemptCount, &d.MaxAttempts, &d.RetryPolicyID, &available, &lease, &first, &completed, &d.ProviderMessageID, &d.LastErrorCode, &d.LastErrorMessage, &httpStatus, &created, &updated)
	if err != nil {
		return d, err
	}
	d.AvailableAt, d.CreatedAt, d.UpdatedAt = fromMillis(available), fromMillis(created), fromMillis(updated)
	d.LeaseUntil, d.FirstAttemptAt, d.CompletedAt = timePtr(lease), timePtr(first), timePtr(completed)
	if httpStatus.Valid {
		v := int(httpStatus.Int64)
		d.LastHTTPStatus = &v
	}
	if d.Status == "succeeded" {
		d.LastErrorCode = ""
		d.LastErrorMessage = ""
	}
	return d, nil
}

func cancelExpired(ctx context.Context, tx *sql.Tx, channelID string, now int64) error {
	rows, err := tx.QueryContext(ctx, `UPDATE deliveries SET status='cancelled',completed_at_ms=?,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error_code='MESSAGE_EXPIRED',last_error_message='message expired',updated_at_ms=? WHERE id IN (SELECT d.id FROM messages m INDEXED BY idx_messages_expires CROSS JOIN deliveries d ON d.message_id=m.id WHERE m.expires_at_ms<=? AND d.channel_id=? AND d.status IN ('pending','retry')) RETURNING id`, now, now, now, channelID)
	if err != nil {
		return err
	}
	defer rows.Close()
	ids := []string{}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	for _, id := range ids {
		if err := reconcileMessage(ctx, tx, id, now); err != nil {
			return err
		}
	}
	return rows.Err()
}
func reconcileMessage(ctx context.Context, tx *sql.Tx, deliveryID string, now int64) error {
	_, err := tx.ExecContext(ctx, `UPDATE messages SET status=(SELECT CASE WHEN sum(CASE WHEN status IN ('pending','processing','retry') THEN 1 ELSE 0 END)>0 THEN 'routed' WHEN sum(CASE WHEN status='cancelled' THEN 1 ELSE 0 END)=count(*) THEN 'cancelled' WHEN sum(CASE WHEN status IN ('succeeded','skipped') THEN 1 ELSE 0 END)=count(*) THEN 'completed' WHEN sum(CASE WHEN status='dead' THEN 1 ELSE 0 END)=count(*) THEN 'failed' ELSE 'partial' END FROM deliveries WHERE message_id=messages.id),updated_at_ms=? WHERE id=(SELECT message_id FROM deliveries WHERE id=?)`, now, deliveryID)
	return err
}
func cancelOne(ctx context.Context, tx *sql.Tx, id string, actor queue.Actor, now time.Time) error {
	result, err := tx.ExecContext(ctx, `UPDATE deliveries SET status='cancelled',completed_at_ms=?,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error_code='CANCELLED_BY_ADMIN',last_error_message='cancelled by administrator',updated_at_ms=? WHERE id=? AND status IN ('pending','retry','processing','dead')`, millis(now), millis(now), id)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return stateError(ctx, tx, id)
	}
	_, err = tx.ExecContext(ctx, `UPDATE delivery_attempts SET finished_at_ms=?,duration_ms=?-started_at_ms,outcome='cancelled',retryable=0,provider_code='CANCELLED_BY_ADMIN',error_message='cancelled by administrator' WHERE delivery_id=? AND outcome='running'`, millis(now), millis(now), id)
	if err != nil {
		return err
	}
	if err := insertQueueAudit(ctx, tx, actor, "delivery.cancel", id, map[string]any{}, now); err != nil {
		return err
	}
	return reconcileMessage(ctx, tx, id, millis(now))
}
func replayOne(ctx context.Context, tx *sql.Tx, id, newID string, actor queue.Actor, now time.Time) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,replay_of_delivery_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,dedup_key,attempt_count,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id) SELECT ?,d.message_id,d.channel_id,d.template_id,d.kind,d.id,c.name,c.provider_type,c.config_version,d.template_version,'pending',d.priority,d.rendered_payload_json,d.payload_hash,d.dedup_key,0,c.max_attempts,?,?,?,rp.id FROM deliveries d JOIN channels c ON c.id=d.channel_id CROSS JOIN retry_policies rp WHERE d.id=? AND d.status='dead' AND c.archived_at_ms IS NULL AND rp.active=1`, newID, millis(now), millis(now), millis(now), id)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return stateError(ctx, tx, id)
	}
	if err := insertQueueAudit(ctx, tx, actor, "delivery.replay", id, map[string]any{"new_delivery_id": newID}, now); err != nil {
		return err
	}
	return reconcileMessage(ctx, tx, newID, millis(now))
}
func stateError(ctx context.Context, tx *sql.Tx, id string) error {
	var exists int
	err := tx.QueryRowContext(ctx, `SELECT 1 FROM deliveries WHERE id=?`, id).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return queue.ErrNotFound
	}
	if err != nil {
		return err
	}
	return queue.ErrConflict
}
func insertQueueAudit(ctx context.Context, tx *sql.Tx, actor queue.Actor, action, id string, summary map[string]any, now time.Time) error {
	encoded, err := json.Marshal(summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(lower(hex(randomblob(16))),'admin',?,?,'delivery',?,?,?,?,?)`, nullString(actor.ID), action, nullString(id), nullString(actor.RequestID), nullString(actor.IPAddress), string(encoded), millis(now))
	return err
}
func safeError(value string) string {
	if len(value) > 1000 {
		return value[:1000]
	}
	return value
}
func safeExcerpt(value string) string {
	if len(value) > 2000 {
		return value[:2000]
	}
	return value
}
