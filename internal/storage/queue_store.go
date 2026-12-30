package storage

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
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT c.id,(c.agent_groups ->> 0),c.provider_type,c.enabled,c.config_json,c.config_version,c.rate_per_second,c.burst,c.max_concurrency,c.timeout_ms,coalesce(cs.cipher_version,0),cs.nonce,cs.ciphertext,c.consecutive_failures FROM channels c LEFT JOIN channel_secrets cs ON cs.channel_id=c.id WHERE c.archived_at_ms IS NULL ORDER BY c.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []queue.Channel{}
	for rows.Next() {
		var item queue.Channel
		var enabled int
		if err := rows.Scan(&item.ID, &item.AgentGroup, &item.ProviderType, &enabled, &item.ConfigJSON, &item.ConfigVersion, &item.RatePerSecond, &item.Burst, &item.MaxConcurrency, &item.TimeoutMS, &item.CipherVersion, &item.Nonce, &item.Ciphertext, &item.ConsecutiveFailures); err != nil {
			return nil, err
		}
		item.Enabled = enabled == 1
		items = append(items, item)
	}
	return items, rows.Err()
}

// 部分索引的条件必须与查询一致。过期清理有批次上限，领取时仍需校验有效期。
const claimFilter = `
    AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts
    AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))
    ORDER BY d.priority DESC,d.available_at_ms,d.created_at_ms LIMIT ?`

const claimDueSQL = `SELECT d.id FROM deliveries d INDEXED BY idx_deliveries_claim WHERE d.channel_id=?` + claimFilter
const claimTestDueSQL = `SELECT d.id FROM deliveries d INDEXED BY idx_deliveries_test_claim WHERE d.channel_id=? AND d.kind='test'` + claimFilter

type cachedPolicy struct {
	raw    string
	policy retrypolicy.Policy
}

// 在进入事务之前预编译，避免持有唯一写连接时再次向池申请连接。
func (s QueueStore) prepare(ctx context.Context, query string) (*sql.Stmt, error) {
	if entry, ok := s.DB.queueStatements.Load(query); ok {
		return entry.(*sql.Stmt), nil
	}
	stmt, err := s.DB.Write.PrepareContext(ctx, query)
	if err != nil {
		return nil, err
	}
	actual, loaded := s.DB.queueStatements.LoadOrStore(query, stmt)
	if loaded {
		stmt.Close()
	}
	return actual.(*sql.Stmt), nil
}

func (s QueueStore) claimSQL(test bool) string {
	due := claimDueSQL
	if test {
		due = claimTestDueSQL
	}
	if s.DB.Postgres() {
		filter := ""
		if test {
			filter = " AND d.kind='test'"
		}
		due = s.DB.LockedIDs(`SELECT d.id FROM deliveries d WHERE d.channel_id=?` + filter + claimFilter)
	}
	return `UPDATE deliveries SET status='processing',attempt_count=attempt_count+1,lease_owner=?,lease_token=` + s.DB.leaseToken() + `,lease_until_ms=?,first_attempt_at_ms=coalesce(first_attempt_at_ms,?),updated_at_ms=? WHERE id IN (` + due + `) RETURNING id,message_id,channel_id,kind,provider_type_snapshot,rendered_payload_json,lease_token,attempt_count,max_attempts,lease_until_ms,retry_policy_id`
}

func (s QueueStore) ClaimDue(ctx context.Context, channelID, owner string, limit int, now, leaseUntil time.Time) ([]queue.ClaimedDelivery, error) {
	return s.CompleteAndClaim(ctx, nil, queue.ClaimRequest{ChannelID: channelID, Owner: owner, Limit: limit, Now: now, LeaseUntil: leaseUntil})
}

// 同一事务先持久化结果和通道健康状态，再按最新熔断状态领取。提交前禁止启动发送。
func (s QueueStore) CompleteAndClaim(ctx context.Context, batch []queue.Completion, req queue.ClaimRequest) ([]queue.ClaimedDelivery, error) {
	c := queueCycle{ctx: ctx, req: req}
	if err := s.runCycles(ctx, batch, []*queueCycle{&c}); err != nil {
		return nil, err
	}
	return c.items, nil
}

type queueCycle struct {
	ctx   context.Context
	req   queue.ClaimRequest
	items []queue.ClaimedDelivery
}

type cycleGroup struct {
	requests    []*queueCycle
	completions []queue.Completion
	done        chan struct{}
	err         error
}

// GroupedCycle 将同一数据库上同时唤醒的原生通道合并，减少 WAL 的同步次数。
// 首个调用方负责提交。每个调度器仍独立预留并发和限流名额，并等待提交后再启动投递。
func (s QueueStore) GroupedCycle(ctx context.Context, batch []queue.Completion, req queue.ClaimRequest) ([]queue.ClaimedDelivery, error) {
	if s.DB.Postgres() || len(batch) > 16 || req.Limit > 16 {
		return s.CompleteAndClaim(ctx, batch, req)
	}
	c := &queueCycle{ctx: ctx, req: req}
	db := s.DB
	db.groupMu.Lock()
	group := db.group
	leader := group == nil
	if leader {
		group = &cycleGroup{done: make(chan struct{})}
		db.group = group
	}
	group.requests = append(group.requests, c)
	group.completions = append(group.completions, batch...)
	if len(group.requests) >= 32 || len(group.completions) >= 64 {
		db.group = nil
	}
	db.groupMu.Unlock()
	if leader {
		time.Sleep(time.Millisecond)
		db.groupMu.Lock()
		if db.group == group {
			db.group = nil
		}
		db.groupMu.Unlock()
		group.err = s.runCycles(ctx, group.completions, group.requests)
		close(group.done)
	} else {
		<-group.done
	}
	// 过期租约、取消或单通道错误会令整批回滚。拆回原事务逐通道核对，隔离故障。
	if group.err != nil {
		if len(group.requests) == 1 || ctx.Err() != nil {
			return nil, group.err
		}
		return s.CompleteAndClaim(ctx, batch, req)
	}
	return c.items, nil
}

func (s QueueStore) runCycles(ctx context.Context, batch []queue.Completion, cycles []*queueCycle) error {
	var claim, testClaim *sql.Stmt
	var err error
	for _, c := range cycles {
		if c.req.Limit <= 0 {
			continue
		}
		claim, err = s.prepare(ctx, s.claimSQL(false))
		if err != nil {
			return err
		}
		testClaim, err = s.prepare(ctx, s.claimSQL(true))
		if err != nil {
			return err
		}
		break
	}
	finish, err := s.prepareCompletions(ctx, batch, claim != nil)
	if err != nil {
		return err
	}
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if finish != nil {
			if err := finish(tx); err != nil {
				return err
			}
		}
		for _, c := range cycles {
			if c.req.Limit <= 0 {
				continue
			}
			c.items = make([]queue.ClaimedDelivery, 0, min(c.req.Limit, 64))
			if err := s.claim(c.ctx, tx, c.req, claim, testClaim, &c.items); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s QueueStore) claim(ctx context.Context, tx *sql.Tx, req queue.ClaimRequest, claim, testClaim *sql.Stmt, claimed *[]queue.ClaimedDelivery) error {
	channelID, owner, limit, now, leaseUntil := req.ChannelID, req.Owner, req.Limit, req.Now, req.LeaseUntil
	// PostgreSQL 先从过期索引找消息，再按 message_id 检查该消息的投递。
	// 用相关聚合避免新库统计不足时从整个通道开始扫描。其他通道或在途任务
	// 单独过期时不触发本通道清理。领取本身仍逐条核对有效期。
	checkExpiry := "TRUE"
	if s.DB.Postgres() {
		checkExpiry = `EXISTS(SELECT 1 FROM ` + pgExpiringMessages + ` WHERE m.expires_at_ms<=?2
            AND (SELECT bool_or(channel_id=?1 AND status IN ('pending','retry'))
                 FROM deliveries WHERE message_id=m.id))`
	}
	// 通道改组与旧调度器退出之间存在短暂间隔。提交领取前再次核对授权，防止旧组拿到新任务的凭据。
	var enabled, expired bool
	err := tx.QueryRowContext(ctx, `SELECT enabled,`+checkExpiry+` FROM channels
        WHERE id=?1 AND archived_at_ms IS NULL AND (blocked_until_ms IS NULL OR blocked_until_ms<=?2)
        AND (?3='' OR ((agent_groups ->> 0)=?3 AND config_version=?4))`+s.DB.forShare(),
		channelID, millis(now), req.AgentGroup, req.ConfigVersion).Scan(&enabled, &expired)
	if errors.Is(err, sql.ErrNoRows) {
		return s.cancelExpired(ctx, tx, channelID, millis(now))
	} else if err != nil {
		return err
	}
	if expired {
		if err := s.cancelExpired(ctx, tx, channelID, millis(now)); err != nil {
			return err
		}
	}
	due := claim
	if !enabled {
		due = testClaim
	}
	rows, err := tx.StmtContext(ctx, due).QueryContext(ctx, owner, millis(leaseUntil), millis(now), millis(now), channelID, millis(now), millis(now), limit)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item queue.ClaimedDelivery
		var lease int64
		if err := rows.Scan(&item.ID, &item.MessageID, &item.ChannelID, &item.Kind, &item.ProviderType, &item.PayloadJSON, &item.LeaseToken, &item.AttemptNo, &item.MaxAttempts, &lease, &item.RetryPolicyID); err != nil {
			return err
		}
		item.LeaseUntil, item.StartedAt = fromMillis(lease), now
		*claimed = append(*claimed, item)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if err := rows.Close(); err != nil {
		return err
	}
	items := *claimed
	policies := map[string]retrypolicy.Policy{}
	for index := range items {
		policy, exists := policies[items[index].RetryPolicyID]
		if !exists {
			var raw string
			if err := tx.QueryRowContext(ctx, `SELECT policy_json FROM retry_policies WHERE id=?`, items[index].RetryPolicyID).Scan(&raw); err != nil {
				return err
			}
			// 策略快照只读。以实际 JSON 为键，数据库修复或替换后也不会沿用旧内容。
			if cached := s.DB.lastPolicy.Load(); cached != nil && cached.raw == raw {
				policy = cached.policy
			} else {
				if err := json.Unmarshal([]byte(raw), &policy); err != nil {
					return err
				}
				if err := policy.Validate(); err != nil {
					return err
				}
				s.DB.lastPolicy.Store(&cachedPolicy{raw, policy})
			}
			policies[items[index].RetryPolicyID] = policy
		}
		items[index].RetryPolicy = policy
	}
	if len(items) == 0 {
		return nil
	}
	args := make([]any, 0, len(items)*7)
	for i, item := range items {
		agent := ""
		if i < len(req.AgentIDs) {
			agent = req.AgentIDs[i]
		}
		args = append(args, agent, fmt.Sprintf("%s:%d", item.ID, item.AttemptNo), item.ID, item.AttemptNo, item.LeaseToken, millis(now), millis(now))
	}
	// 重试的计时从本次领取开始，first_attempt_at_ms 仍记录首次尝试。
	_, err = tx.ExecContext(ctx, `INSERT INTO delivery_attempts(agent_id,id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms) VALUES `+valueRows("(?,?,?,?,?,?,'running',?)", len(items)), args...)
	return err
}

func (s QueueStore) NextWake(ctx context.Context, channelID string, now time.Time) (time.Time, bool, error) {
	var enabled bool
	var blocked sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT enabled,blocked_until_ms FROM channels WHERE id=? AND archived_at_ms IS NULL`, channelID).Scan(&enabled, &blocked); errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	} else if err != nil {
		return time.Time{}, false, err
	}
	dueQuery := `SELECT min(d.available_at_ms) FROM deliveries d` + s.DB.index("idx_deliveries_channel_due") + ` WHERE d.channel_id=? AND d.status IN ('pending','retry') AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))`
	if !enabled {
		dueQuery = `SELECT min(d.available_at_ms) FROM deliveries d` + s.DB.index("idx_deliveries_test_due") + ` WHERE d.channel_id=? AND d.kind='test' AND d.status IN ('pending','retry') AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))`
	}
	var due, expiry sql.NullInt64
	if err := s.DB.Read.QueryRowContext(ctx, dueQuery, channelID, millis(now)).Scan(&due); err != nil {
		return time.Time{}, false, err
	}
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(m.expires_at_ms) FROM `+s.DB.expiryJoin()+` WHERE m.expires_at_ms IS NOT NULL AND d.channel_id=? AND d.status IN ('pending','retry')`, channelID).Scan(&expiry); err != nil {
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
SELECT d.channel_id FROM deliveries d`+s.DB.index("idx_deliveries_due")+` JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND c.enabled=1 AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)
UNION ALL
SELECT d.channel_id FROM deliveries d`+s.DB.index("idx_deliveries_test_due")+` JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.kind='test' AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)
UNION ALL
SELECT d.channel_id FROM `+s.DB.expiryJoin()+` JOIN channels c ON c.id=d.channel_id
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
	if err := s.DB.Read.QueryRowContext(ctx, `SELECT min(lease_until_ms) FROM deliveries`+s.DB.index("idx_deliveries_lease")+` WHERE status='processing'`).Scan(&value); err != nil {
		return time.Time{}, false, err
	}
	if !value.Valid {
		return time.Time{}, false, nil
	}
	return fromMillis(value.Int64), true, nil
}

func (s QueueStore) Complete(ctx context.Context, item queue.Completion) (bool, error) {
	err := s.CompleteBatch(ctx, []queue.Completion{item})
	if errors.Is(err, queue.ErrStaleLease) {
		return false, nil
	}
	return err == nil, err
}

// 同一批结果按顺序更新通道健康状态。租约失效时回滚整批，由调度器逐条重算。
func (s QueueStore) CompleteBatch(ctx context.Context, items []queue.Completion) error {
	if len(items) == 0 {
		return nil
	}
	_, err := s.CompleteAndClaim(ctx, items, queue.ClaimRequest{})
	return err
}

func (s QueueStore) prepareCompletions(ctx context.Context, items []queue.Completion, refill bool) (func(*sql.Tx) error, error) {
	if len(items) == 0 {
		return nil, nil
	}
	deliveries := make([]any, 0, 9*len(items))
	attempts := make([]any, 0, 12*len(items))
	ids := make([]any, 1, len(items)+1)
	var latest int64
	for _, item := range items {
		status := "dead"
		var available, retryAfter any
		code, message := providerText(item.ErrorCode), safeError(item.ErrorMessage)
		if item.Outcome == "success" {
			status, code, message = "succeeded", "", ""
		} else if item.Outcome == "retry" {
			status, available = "retry", millis(item.AvailableAt)
		}
		if !item.RetryAfter.IsZero() {
			retryAfter = millis(item.RetryAfter)
		}
		finished := millis(item.FinishedAt)
		latest = max(latest, finished)
		ids = append(ids, item.DeliveryID)
		deliveries = append(deliveries, item.DeliveryID, item.LeaseToken, status, available, finished, providerText(item.ProviderMessageID), code, message, item.HTTPStatus)
		attempts = append(attempts, item.ProviderDurationMS, item.DeliveryID, item.LeaseToken, finished, item.Outcome, boolInt(item.Retryable), retryAfter, item.HTTPStatus, providerText(item.ErrorCode), providerText(item.ProviderMessageID), safeError(item.ErrorMessage), safeExcerpt(item.ResponseExcerpt))
	}
	deliveryRow, attemptRow := "(?,?,?,?,?,?,?,?,?)", "(?,?,?,?,?,?,?,?,?,?,?,?)"
	if s.DB.Postgres() {
		// VALUES 作为独立临时表时不能从目标列推断类型，尤其是整批都为 NULL 的列。
		deliveryRow = "(?,?,?,?::bigint,?::bigint,?,?,?,?::integer)"
		attemptRow = "(?::bigint,?,?,?::bigint,?,?::integer,?::bigint,?::integer,?,?,?,?)"
	}
	deliveryUpdate, err := s.queueUpdate(ctx, len(items), `WITH b(did,token,state,available,finished,provider_id,code,message,http) AS (VALUES `+valueRows(deliveryRow, len(items))+`)
            UPDATE deliveries SET status=b.state,available_at_ms=coalesce(b.available,available_at_ms),
                lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,
                completed_at_ms=CASE WHEN b.state!='retry' THEN b.finished END,
                provider_message_id=nullif(b.provider_id,''),last_error_code=nullif(b.code,''),
                last_error_message=nullif(b.message,''),last_http_status=nullif(b.http,0),updated_at_ms=b.finished
            FROM b WHERE id=b.did AND status='processing' AND lease_token=b.token AND lease_until_ms>b.finished`)
	if err != nil {
		return nil, err
	}
	attemptUpdate, err := s.queueUpdate(ctx, len(items), `WITH b(provider_ms,did,token,finished,state,can_retry,after_ms,http,code,provider_id,message,excerpt) AS (VALUES `+valueRows(attemptRow, len(items))+`)
            UPDATE delivery_attempts SET provider_duration_ms=b.provider_ms,finished_at_ms=b.finished,duration_ms=b.finished-started_at_ms,
                outcome=b.state,retryable=b.can_retry,retry_after_ms=b.after_ms,http_status=nullif(b.http,0),
                provider_code=nullif(b.code,''),provider_message_id=nullif(b.provider_id,''),
                error_message=nullif(b.message,''),response_excerpt=nullif(b.excerpt,'')
            FROM b WHERE delivery_id=b.did AND lease_token=b.token AND outcome='running'`)
	if err != nil {
		return nil, err
	}
	reconcile, err := s.queueUpdate(ctx, len(items), s.DB.reconcileSQL(len(items)))
	if err != nil {
		return nil, err
	}
	return func(tx *sql.Tx) error {
		if s.DB.Postgres() {
			if err := lockCompletionChannels(ctx, tx, items, refill); err != nil {
				return err
			}
		}
		// 用租约约束两次批量更新。影响行数不足说明有过期、重复或缺失记录。
		result, err := deliveryUpdate(ctx, tx, deliveries...)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != int64(len(items)) {
			return queue.ErrStaleLease
		}
		result, err = attemptUpdate(ctx, tx, attempts...)
		if err != nil {
			return err
		}
		if n, err := result.RowsAffected(); err != nil {
			return err
		} else if n != int64(len(items)) {
			return sql.ErrNoRows
		}
		for _, item := range items {
			if err := persistChannelHealth(ctx, tx, item); err != nil {
				return err
			}
		}
		if err := s.DB.lockMessages(ctx, tx, ids[1:]); err != nil {
			return err
		}
		ids[0] = latest
		_, err = reconcile(ctx, tx, ids...)
		return err
	}, nil
}

// 停用通道和入队都先锁通道，再变更任务和计数。写回也按此顺序取锁，
// 避免持有设备行或计数行时再等待通道。同通道纯成功且无需补领时不额外查询。
func lockCompletionChannels(ctx context.Context, tx *sql.Tx, items []queue.Completion, refill bool) error {
	var ids []any
	write := false
	for _, item := range items {
		change := item.PersistHealth || item.Outcome != "success"
		if change || refill {
			write = write || change
			if len(ids) == 0 || ids[len(ids)-1] != item.ChannelID {
				ids = append(ids, item.ChannelID)
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	lock := " FOR SHARE"
	if write {
		lock = " FOR NO KEY UPDATE"
	}
	_, err := tx.ExecContext(ctx, `SELECT id FROM channels WHERE id IN (`+valueRows("?", len(ids))+`) ORDER BY id`+lock, ids...)
	return err
}

// 仅缓存常用的整批大小，避免为每一种尾批都保留大 SQL 和参数空间。
func (s QueueStore) queueUpdate(ctx context.Context, n int, query string) (func(context.Context, *sql.Tx, ...any) (sql.Result, error), error) {
	if n > 64 || n&(n-1) != 0 {
		return func(ctx context.Context, tx *sql.Tx, args ...any) (sql.Result, error) {
			return tx.ExecContext(ctx, query, args...)
		}, nil
	}
	stmt, err := s.prepare(ctx, query)
	if err != nil {
		return nil, err
	}
	return func(ctx context.Context, tx *sql.Tx, args ...any) (sql.Result, error) {
		return tx.StmtContext(ctx, stmt).ExecContext(ctx, args...)
	}, nil
}

func valueRows(row string, n int) string {
	return strings.TrimSuffix(strings.Repeat(row+",", n), ",")
}

func persistChannelHealth(ctx context.Context, tx *sql.Tx, item queue.Completion) error {
	var err error
	if item.Outcome == "success" {
		if item.PersistHealth {
			// 已在途的成功请求不能提前解除同批或前一批触发的熔断与 Retry-After。
			_, err = tx.ExecContext(ctx, `UPDATE channels SET health_status='healthy',consecutive_failures=0,
                blocked_until_ms=CASE WHEN blocked_until_ms>? THEN blocked_until_ms END,
                last_success_at_ms=?,last_error_code=NULL,last_error_message=NULL,updated_at_ms=? WHERE id=?`,
				millis(item.FinishedAt), millis(item.FinishedAt), millis(item.FinishedAt), item.ChannelID)
		}
	} else {
		var blocked any
		if !item.BlockedUntil.IsZero() {
			blocked = millis(item.BlockedUntil)
		}
		_, err = tx.ExecContext(ctx, `UPDATE channels SET health_status=?,consecutive_failures=?,blocked_until_ms=CASE WHEN CAST(? AS BIGINT) IS NULL THEN blocked_until_ms WHEN blocked_until_ms IS NULL OR blocked_until_ms<? THEN ? ELSE blocked_until_ms END,last_error_at_ms=?,last_error_code=nullif(?,''),last_error_message=nullif(?,''),updated_at_ms=? WHERE id=?`, item.HealthStatus, item.ConsecutiveFailures, blocked, blocked, blocked, millis(item.FinishedAt), providerText(item.ErrorCode), safeError(item.ErrorMessage), millis(item.FinishedAt), item.ChannelID)
	}
	return err
}

func (s QueueStore) RecoverExpired(ctx context.Context, now time.Time, limit int, backoff func(int, retrypolicy.Policy) time.Duration) (int, error) {
	count := 0
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		rows, err := tx.QueryContext(ctx, `SELECT d.id,d.attempt_count,d.max_attempts,d.lease_token,CASE WHEN m.expires_at_ms IS NOT NULL AND m.expires_at_ms<=? THEN 1 ELSE 0 END,rp.policy_json FROM deliveries d JOIN messages m ON m.id=d.message_id JOIN retry_policies rp ON rp.id=d.retry_policy_id WHERE d.status='processing' AND d.lease_until_ms<? ORDER BY d.lease_until_ms LIMIT ?`+s.DB.skipDeliveries(), millis(now), millis(now), limit)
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
		ids := make([]any, 0, len(items))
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
			ids = append(ids, i.id)
		}
		if len(ids) == 0 {
			return nil
		}
		return s.DB.reconcileMessages(ctx, tx, ids, millis(now))
	})
	if err != nil {
		return 0, err
	}
	return count, nil
}

func (s QueueStore) List(ctx context.Context, options queue.ListOptions) (queue.Page, error) {
	where, args := []string{"1=1"}, []any{time.Now().UnixMilli()}
	if options.Dead {
		where = append(where, "d.status='dead'")
	}
	// 复用概览中待处理数量和成功率分母的定义，组合筛选不改变任务的实际状态。
	switch options.Status {
	case "backlog":
		where = append(where, "d.status IN ('pending','processing','retry')")
	case "succeeded_or_dead":
		where = append(where, "d.status IN ('succeeded','dead')")
	default:
		if options.Status != "" {
			where, args = append(where, "d.status=?"), append(args, options.Status)
		}
	}
	for _, filter := range []struct{ column, value string }{{"d.channel_id", options.Channel}, {"d.provider_type_snapshot", options.Provider}, {"d.message_id", options.MessageID}} {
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
	item, err := scanDelivery(s.DB.Read.QueryRowContext(ctx, deliverySelect+` WHERE d.id=?`, time.Now().UnixMilli(), id))
	if errors.Is(err, sql.ErrNoRows) {
		return item, queue.ErrNotFound
	}
	if err != nil {
		return item, err
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT agent_id,provider_duration_ms,id,attempt_no,started_at_ms,finished_at_ms,duration_ms,outcome,retryable,retry_after_ms,http_status,coalesce(provider_code,''),coalesce(provider_message_id,''),coalesce(error_message,''),coalesce(response_excerpt,'') FROM delivery_attempts WHERE delivery_id=? ORDER BY attempt_no`, id)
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
		if err := rows.Scan(&a.AgentID, &a.ProviderDurationMS, &a.ID, &a.AttemptNo, &started, &finished, &duration, &a.Outcome, &retryable, &retryAfter, &httpStatus, &a.ProviderCode, &a.ProviderMessageID, &a.ErrorMessage, &a.ResponseExcerpt); err != nil {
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
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return s.cancelOne(ctx, tx, id, actor, now) })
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
		return s.DB.reconcileMessage(ctx, tx, id, millis(now))
	})
}
func (s QueueStore) Replay(ctx context.Context, id string, actor queue.Actor, now time.Time, newID string) (string, error) {
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return s.replayOne(ctx, tx, id, newID, actor, now) })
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
				if err := s.replayOne(ctx, tx, id, value, actor, now); err != nil {
					return err
				}
				created = append(created, value)
			} else if err := s.cancelOne(ctx, tx, id, actor, now); err != nil {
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

const deliverySelect = `SELECT d.id,d.message_id,d.channel_id,d.channel_name_snapshot,d.provider_type_snapshot,d.kind,d.status,coalesce(d.replay_of_delivery_id,''),d.priority,d.attempt_count,d.max_attempts,d.retry_policy_id,d.available_at_ms,d.lease_until_ms,d.first_attempt_at_ms,d.completed_at_ms,coalesce(d.provider_message_id,''),coalesce(d.last_error_code,''),coalesce(d.last_error_message,''),d.last_http_status,d.created_at_ms,d.updated_at_ms,
 CASE WHEN d.provider_type_snapshot='notifyrelay' THEN coalesce((SELECT CASE
 WHEN read_ms IS NOT NULL THEN 'read' WHEN ack_ms IS NOT NULL THEN 'received'
 WHEN cancelled=1 THEN 'cancelled' WHEN expires_ms<=? THEN 'expired'
 ELSE 'enqueued' END FROM push_inbox WHERE delivery_id=d.id),'') ELSE '' END
 FROM deliveries d`

func scanDelivery(row scanner) (queue.Delivery, error) {
	var d queue.Delivery
	var available, created, updated int64
	var lease, first, completed, httpStatus sql.NullInt64
	err := row.Scan(&d.ID, &d.MessageID, &d.ChannelID, &d.ChannelName, &d.ProviderType, &d.Kind, &d.Status, &d.ReplayOfDeliveryID, &d.Priority, &d.AttemptCount, &d.MaxAttempts, &d.RetryPolicyID, &available, &lease, &first, &completed, &d.ProviderMessageID, &d.LastErrorCode, &d.LastErrorMessage, &httpStatus, &created, &updated, &d.DeviceStatus)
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

// 限制单次写事务的清理量。剩余过期任务由 NextWake 立即唤醒继续处理。
func (s QueueStore) cancelExpired(ctx context.Context, tx *sql.Tx, channelID string, now int64) error {
	expired := s.DB.lockedIDs(`SELECT d.id FROM `+s.DB.expiryJoin()+` WHERE m.expires_at_ms<=? AND d.channel_id=? AND d.status IN ('pending','retry') LIMIT 128`, s.DB.skipDeliveries())
	rows, err := tx.QueryContext(ctx, `UPDATE deliveries SET status='cancelled',completed_at_ms=?,lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,last_error_code='MESSAGE_EXPIRED',last_error_message='message expired',updated_at_ms=? WHERE id IN (`+expired+`) RETURNING id`, now, now, now, channelID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var ids []any
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return err
		}
		ids = append(ids, id)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if len(ids) == 0 {
		return nil
	}
	return s.DB.reconcileMessages(ctx, tx, ids, now)
}

func (d *Database) reconcileMessage(ctx context.Context, tx *sql.Tx, deliveryID string, now int64) error {
	return d.reconcileMessages(ctx, tx, []any{deliveryID}, now)
}

// 重放和多通道消息必须汇总所有投递，包含本批以外的历史结果。
const messageStatus = `(SELECT CASE
            WHEN count(*) FILTER (WHERE status IN ('pending','processing','retry'))>0 THEN 'routed'
            WHEN count(*) FILTER (WHERE status='cancelled')=count(*) THEN 'cancelled'
            WHEN count(*) FILTER (WHERE status IN ('succeeded','skipped'))=count(*) THEN 'completed'
            WHEN count(*) FILTER (WHERE status='dead')=count(*) THEN 'failed'
            ELSE 'partial' END FROM deliveries WHERE message_id=messages.id)`

// 先取出本批投递对应的消息 ID，便于 PostgreSQL 对小批次按主键查找，
// 避免加锁和汇总时分别对整张消息表做哈希连接。
func pgMessageBatch(n int) string {
	return `id=ANY(ARRAY(SELECT message_id FROM deliveries WHERE id IN (` + valueRows("?", n) + `)))`
}

func (d *Database) reconcileSQL(n int) string {
	if d.Postgres() {
		return `UPDATE messages SET status=` + messageStatus + `,updated_at_ms=? WHERE ` + pgMessageBatch(n)
	}
	// SQLite 用覆盖索引探测第二条记录，单条投递时直接映射结果。
	return `UPDATE messages SET status=CASE
        WHEN NOT EXISTS(SELECT 1 FROM deliveries WHERE message_id=messages.id LIMIT 1 OFFSET 1)
        THEN CASE
            WHEN d.status IN ('succeeded','skipped') THEN 'completed'
            WHEN d.status='dead' THEN 'failed'
            WHEN d.status='cancelled' THEN 'cancelled'
            ELSE 'routed' END
        ELSE ` + messageStatus + `
        END, updated_at_ms=?
        FROM deliveries AS d WHERE d.id IN (` + valueRows("?", n) + `) AND messages.id=d.message_id`
}

// 并发完成同一条消息的不同通道时，先按固定顺序锁住消息行。下一条聚合语句在
// READ COMMITTED 下重新取得快照，才能看到刚才等待的其他事务所提交的投递结果。
func (d *Database) lockMessages(ctx context.Context, tx *sql.Tx, ids []any) error {
	if !d.Postgres() || len(ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `SELECT id FROM messages WHERE `+pgMessageBatch(len(ids))+` ORDER BY id FOR NO KEY UPDATE`, ids...)
	return err
}

func (d *Database) reconcileMessages(ctx context.Context, tx *sql.Tx, ids []any, now int64) error {
	if err := d.lockMessages(ctx, tx, ids); err != nil {
		return err
	}
	_, err := tx.ExecContext(ctx, d.reconcileSQL(len(ids)), append([]any{now}, ids...)...)
	return err
}

func (s QueueStore) cancelOne(ctx context.Context, tx *sql.Tx, id string, actor queue.Actor, now time.Time) error {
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
	return s.DB.reconcileMessage(ctx, tx, id, millis(now))
}
func (s QueueStore) replayOne(ctx context.Context, tx *sql.Tx, id, newID string, actor queue.Actor, now time.Time) error {
	result, err := tx.ExecContext(ctx, `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,replay_of_delivery_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,dedup_key,attempt_count,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id) SELECT ?,d.message_id,d.channel_id,d.template_id,d.kind,d.id,c.name,c.provider_type,c.config_version,d.template_version,'pending',d.priority,d.rendered_payload_json,d.payload_hash,d.dedup_key,0,c.max_attempts,?,?,?,rp.id FROM deliveries d JOIN channels c ON c.id=d.channel_id CROSS JOIN retry_policies rp WHERE d.id=? AND d.status='dead' AND c.archived_at_ms IS NULL AND rp.active=1`+s.DB.forShare(), newID, millis(now), millis(now), millis(now), id)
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
	return s.DB.reconcileMessage(ctx, tx, newID, millis(now))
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
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,?,'delivery',?,?,?,?,?)`, AuditID(), nullString(actor.ID), action, nullString(id), nullString(actor.RequestID), nullString(actor.IPAddress), string(encoded), millis(now))
	return err
}

// 上游可能返回二进制片段，按字节截断也可能切开多字节字符。避免一条响应使整批结果无法提交。
func providerText(value string) string {
	return strings.ReplaceAll(strings.ToValidUTF8(value, ""), "\x00", "")
}

func safeError(value string) string {
	return providerText(value[:min(len(value), 1000)])
}

func safeExcerpt(value string) string {
	return providerText(value[:min(len(value), 2000)])
}

func (s QueueStore) ExpirePending(ctx context.Context, channel string, now time.Time) (time.Time, error) {
	var expiry sql.NullInt64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT min(m.expires_at_ms) FROM `+s.DB.expiryJoin()+` WHERE m.expires_at_ms IS NOT NULL AND d.channel_id=? AND d.status IN ('pending','retry')`, channel).Scan(&expiry)
	if err != nil || !expiry.Valid {
		return time.Time{}, err
	}
	if expiry.Int64 > millis(now) {
		return fromMillis(expiry.Int64), nil
	}
	return now, WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return s.cancelExpired(ctx, tx, channel, millis(now)) })
}
