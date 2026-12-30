package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

type QueueStore struct {
	DB    *Database
	Clock clock.Clock
}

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

// 后台清理允许短暂滞后。普通领取、测试和补领都必须在选取候选时过滤过期任务。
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

// 一次 SQLite 提交最多合并 128 条写回。更大的批次会拉长其他写入的等待时间。
const maxSQLiteGroup = 128

type queueQueries struct {
	wake, claim, testClaim string
	complete               map[completionShape]completionSQL
}

type completionShape struct {
	n       int
	success bool
}

type completionSQL struct {
	delivery, attempt, lock, reconcile string
}

// 两个数据库各只生成一次调度 SQL。写回仅保留常用批量形状，零散尾批即时构造。
func buildQueueQueries(db *Database) queueQueries {
	s := QueueStore{DB: db}
	q := queueQueries{wake: nextWakeSQL(db), claim: s.claimSQL(false), testClaim: s.claimSQL(true), complete: make(map[completionShape]completionSQL, 16)}
	limit := maxSQLiteGroup
	if db.Postgres() {
		q.claim = postgresClaimSQL(q.claim)
		q.testClaim = postgresClaimSQL(q.testClaim)
		limit = 64
	}
	for n := 1; n <= limit; n *= 2 {
		for _, success := range []bool{false, true} {
			shape := completionShape{n, success}
			q.complete[shape] = s.buildCompletionSQL(shape)
		}
	}
	return q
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
	var err error
	if s.DB.Postgres() {
		err = s.postgresCycle(ctx, batch, &c)
	} else {
		// 有其他通道正在写回时，利用等锁时间收集下一批。空闲时走原事务，
		// 不加合批定时器。首次领取和单独完成无需等待其他通道补领。
		if len(batch) > 0 && len(batch) <= maxSQLiteGroup/2 && req.Limit > 0 && req.Limit <= maxSQLiteGroup/2 {
			if !s.DB.cycleWriter.TryLock() {
				return s.groupSQLite(ctx, batch, req, false)
			}
			defer s.DB.cycleWriter.Unlock()
		}
		err = s.sqliteCycles(ctx, batch, []*queueCycle{&c})
	}
	if err != nil {
		return nil, err
	}
	return c.items, nil
}

type queueCycle struct {
	ctx   context.Context
	req   queue.ClaimRequest
	items []queue.ClaimedDelivery
	batch []queue.Completion
}

type cycleGroup struct {
	requests []*queueCycle
	count    int
	done     chan struct{}
	err      error
}

// GroupedCycle 将同一数据库上同时唤醒的原生通道合并，减少 WAL 的同步次数。
// 首个调用方负责提交。每个调度器仍独立预留并发和限流名额，并等待提交后再启动投递。
func (s QueueStore) GroupedCycle(ctx context.Context, batch []queue.Completion, req queue.ClaimRequest) ([]queue.ClaimedDelivery, error) {
	if s.DB.Postgres() || len(batch) > 16 || req.Limit > 16 {
		return s.CompleteAndClaim(ctx, batch, req)
	}
	return s.groupSQLite(ctx, batch, req, true)
}

func (s QueueStore) groupSQLite(ctx context.Context, batch []queue.Completion, req queue.ClaimRequest, wait bool) ([]queue.ClaimedDelivery, error) {
	c := &queueCycle{ctx: ctx, req: req, batch: batch}
	db := s.DB
	db.groupMu.Lock()
	group := db.group
	leader := group == nil || group.count+len(batch) > maxSQLiteGroup
	if leader {
		group = &cycleGroup{done: make(chan struct{})}
		db.group = group
	}
	group.requests = append(group.requests, c)
	group.count += len(batch)
	if len(group.requests) >= 32 || group.count >= maxSQLiteGroup {
		db.group = nil
	}
	db.groupMu.Unlock()
	if leader {
		// 仅原生推送保留短合批窗口。等待写回时不持有分组锁。
		if wait {
			time.Sleep(time.Millisecond)
		}
		db.cycleWriter.Lock()
		db.groupMu.Lock()
		if db.group == group {
			db.group = nil
		}
		db.groupMu.Unlock()
		// 冻结分组后再一次性分配，避免在分组锁内反复复制大批量结果。
		merged := batch
		if len(group.requests) > 1 {
			merged = make([]queue.Completion, 0, group.count)
			for _, request := range group.requests {
				merged = append(merged, request.batch...)
			}
		}
		group.err = s.sqliteCycles(ctx, merged, group.requests)
		db.cycleWriter.Unlock()
		close(group.done)
	} else {
		<-group.done
	}
	// 过期租约、取消或单通道错误会令整批回滚。拆回原事务逐通道核对，隔离故障。
	if group.err != nil {
		if len(group.requests) == 1 || ctx.Err() != nil {
			return nil, group.err
		}
		// 回退时不再合批，也不能返回回滚前领取的旧租约。
		c.items = nil
		if err := s.sqliteCycles(ctx, batch, []*queueCycle{c}); err != nil {
			return nil, err
		}
	}
	return c.items, nil
}

// SQLite 的小批可合并多个通道，分别使用各自的上下文领取任务。
func (s QueueStore) sqliteCycles(ctx context.Context, batch []queue.Completion, cycles []*queueCycle) error {
	var claim, testClaim *sql.Stmt
	var err error
	for _, c := range cycles {
		if c.req.Limit <= 0 {
			continue
		}
		claim, err = s.DB.prepareWrite(ctx, s.DB.queueQueries.claim)
		if err != nil {
			return err
		}
		testClaim, err = s.DB.prepareWrite(ctx, s.DB.queueQueries.testClaim)
		if err != nil {
			return err
		}
		break
	}
	writes := s.completionWrites(batch, false)
	// 在进入 SQLite 唯一的写连接前预编译，避免为每种尾批保留大 SQL。
	if n := len(batch); n > 0 && n <= maxSQLiteGroup && n&(n-1) == 0 {
		for i := range writes {
			writes[i].stmt, err = s.DB.prepareWrite(ctx, writes[i].query)
			if err != nil {
				return err
			}
		}
	}
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		for _, w := range writes {
			var result sql.Result
			var err error
			if w.stmt != nil {
				result, err = tx.StmtContext(ctx, w.stmt).ExecContext(ctx, w.args...)
			} else {
				result, err = tx.ExecContext(ctx, w.query, w.args...)
			}
			if err != nil {
				return err
			}
			if w.missing != nil {
				n, err := result.RowsAffected()
				if err != nil {
					return err
				}
				if n != int64(len(batch)) {
					return w.missing
				}
			}
		}
		for _, c := range cycles {
			if c.req.Limit <= 0 {
				continue
			}
			if err := s.sqliteClaim(tx, c, claim, testClaim); err != nil {
				return err
			}
		}
		// 事务只绑定首个通道的上下文。后续通道领取期间，先前的调度器
		// 可能已因热更新退出，提交前再次检查所有参与者。
		if len(cycles) > 1 {
			for _, c := range cycles {
				if err := c.ctx.Err(); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// 通道改组与旧调度器退出之间存在短暂间隔。领取前再核对授权，防止旧组拿到新任务的凭据。
const claimChannelSQL = `SELECT enabled=1 FROM channels
        WHERE id=?1 AND archived_at_ms IS NULL AND (blocked_until_ms IS NULL OR blocked_until_ms<=?2)
        AND (?3='' OR ((agent_groups ->> 0)=?3 AND config_version=?4))`

// 在通道锁和上一批写回完成后刷新时间，避免把等锁前仍有效的消息领走。
// 调度器预留的租约时长保持不变，直接调用方可以传入固定时间。
func (s QueueStore) claimArgs(req queue.ClaimRequest) (time.Time, []any) {
	now, until := req.Now, req.LeaseUntil
	if s.Clock != nil {
		now = s.Clock.Now()
		until = now.Add(req.LeaseUntil.Sub(req.Now))
	}
	ms := millis(now)
	return now, []any{req.Owner, millis(until), ms, ms, req.ChannelID, ms, ms, req.Limit}
}

func (c *queueCycle) channelArgs() []any {
	return []any{c.req.ChannelID, millis(c.req.Now), c.req.AgentGroup, c.req.ConfigVersion}
}

func (s QueueStore) sqliteClaim(tx *sql.Tx, c *queueCycle, claim, testClaim *sql.Stmt) error {
	var enabled bool
	err := tx.QueryRowContext(c.ctx, claimChannelSQL, c.channelArgs()...).Scan(&enabled)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	} else if err != nil {
		return err
	}
	if !enabled {
		claim = testClaim
	}
	now, args := s.claimArgs(c.req)
	rows, err := tx.StmtContext(c.ctx, claim).QueryContext(c.ctx, args...)
	if err != nil {
		return err
	}
	if err := s.readClaims(c, rows, now); err != nil {
		rows.Close()
		return err
	}
	if len(c.items) == 0 {
		return nil
	}
	policies, attempts := c.attemptStatements()
	rows, err = tx.QueryContext(c.ctx, policies.query, policies.args...)
	if err != nil {
		return err
	}
	if err := s.readPolicies(rows, c.items); err != nil {
		rows.Close()
		return err
	}
	_, err = tx.ExecContext(c.ctx, attempts.query, attempts.args...)
	return err
}

// 两个驱动共用领取结果的解码和策略校验。正常返回时读至 EOF，提前失败由调用方关闭结果集。
type queueRows interface {
	scanner
	Next() bool
	Err() error
}

func (s QueueStore) readClaims(c *queueCycle, rows queueRows, now time.Time) error {
	c.items = make([]queue.ClaimedDelivery, 0, min(c.req.Limit, 64))
	// Scan 每次覆盖同一组字段，追加时复制结果，避免每条投递分配扫描参数。
	var item queue.ClaimedDelivery
	var lease int64
	var raw, previous string
	fields := []any{&item.ID, &item.MessageID, &item.ChannelID, &item.Kind, &item.ProviderType, &item.PayloadJSON, &item.LeaseToken, &item.AttemptNo, &item.MaxAttempts, &lease, &item.RetryPolicyID, &raw}
	pg := s.DB.Postgres()
	if !pg {
		fields = fields[:len(fields)-1]
	}
	for rows.Next() {
		if err := rows.Scan(fields...); err != nil {
			return err
		}
		if pg && (len(c.items) == 0 || item.RetryPolicyID != previous) {
			policy, err := s.decodePolicy(raw)
			if err != nil {
				return err
			}
			item.RetryPolicy = policy
			previous = item.RetryPolicyID
		}
		item.LeaseUntil, item.StartedAt = fromMillis(lease), now
		c.items = append(c.items, item)
	}
	return rows.Err()
}

func (c *queueCycle) attemptStatements() (policies, attempts queueStatement) {
	// 按返回顺序记录预留的 Agent，必须与调度器绑定执行器的顺序一致。
	seen := make(map[string]bool)
	attempts.args = make([]any, 0, len(c.items)*7)
	for i, item := range c.items {
		if !seen[item.RetryPolicyID] {
			seen[item.RetryPolicyID] = true
			policies.args = append(policies.args, item.RetryPolicyID)
		}
		agent := ""
		if i < len(c.req.AgentIDs) {
			agent = c.req.AgentIDs[i]
		}
		now := millis(item.StartedAt)
		attempts.args = append(attempts.args, agent, item.ID+":"+strconv.Itoa(item.AttemptNo), item.ID, item.AttemptNo, item.LeaseToken, now, now)
	}
	policies.query = `SELECT id,policy_json FROM retry_policies WHERE id IN (` + valueRows("?", len(policies.args)) + ")"
	attempts.query = `INSERT INTO delivery_attempts(agent_id,id,delivery_id,attempt_no,lease_token,started_at_ms,outcome,created_at_ms) VALUES ` + valueRows("(?,?,?,?,?,?,'running',?)", len(c.items))
	return policies, attempts
}

// 策略快照只读。以实际 JSON 为键，数据库修复或替换后也不会沿用旧内容。
func (s QueueStore) decodePolicy(raw string) (retrypolicy.Policy, error) {
	if cached := s.DB.lastPolicy.Load(); cached != nil && cached.raw == raw {
		return cached.policy, nil
	}
	var policy retrypolicy.Policy
	if err := json.Unmarshal([]byte(raw), &policy); err != nil {
		return policy, err
	}
	if err := policy.Validate(); err != nil {
		return policy, err
	}
	s.DB.lastPolicy.Store(&cachedPolicy{raw, policy})
	return policy, nil
}

func (s QueueStore) readPolicies(rows queueRows, items []queue.ClaimedDelivery) error {
	policies := map[string]retrypolicy.Policy{}
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			return err
		}
		policy, err := s.decodePolicy(raw)
		if err != nil {
			return err
		}
		policies[id] = policy
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for i := range items {
		policy, ok := policies[items[i].RetryPolicyID]
		if !ok {
			return sql.ErrNoRows
		}
		items[i].RetryPolicy = policy
	}
	return nil
}

// (channel_id,status,available_at_ms) 的前两列必须是等值条件，才能在各状态
// 找到首条有效投递后停止。禁用通道只取测试投递，熔断时间与到期时间同一快照读取。
func nextWakeSQL(d *Database) string {
	first := func(status string, test bool) string {
		index, filter := "idx_deliveries_channel_due", ""
		if test {
			index, filter = "idx_deliveries_test_due", " AND d.kind='test'"
		}
		return `(SELECT d.available_at_ms FROM deliveries d` + d.index(index) + ` WHERE d.channel_id=c.id AND d.status='` + status + `'` + filter + `
            AND d.attempt_count<d.max_attempts AND EXISTS(SELECT 1 FROM messages m WHERE m.id=d.message_id AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?1))
            ORDER BY d.available_at_ms LIMIT 1)`
	}
	due := func(status string) string {
		return "CASE WHEN c.enabled=1 THEN " + first(status, false) + " ELSE " + first(status, true) + " END"
	}
	return "SELECT c.blocked_until_ms," + due("pending") + "," + due("retry") + " FROM channels c WHERE c.id=?2 AND c.archived_at_ms IS NULL"
}

func (s QueueStore) NextWake(ctx context.Context, channelID string, now time.Time) (time.Time, bool, error) {
	var blocked, pending, retry sql.NullInt64
	err := s.DB.Read.QueryRowContext(ctx, s.DB.queueQueries.wake, millis(now), channelID).Scan(&blocked, &pending, &retry)
	if errors.Is(err, sql.ErrNoRows) {
		return time.Time{}, false, nil
	}
	if err != nil {
		return time.Time{}, false, err
	}
	due := pending
	if !due.Valid || retry.Valid && retry.Int64 < due.Int64 {
		due = retry
	}
	if !due.Valid {
		return time.Time{}, false, nil
	}
	if blocked.Valid && blocked.Int64 > due.Int64 {
		due = blocked
	}
	return fromMillis(due.Int64), true, nil
}

func (s QueueStore) DiscoverDue(ctx context.Context, now time.Time) ([]string, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT DISTINCT channel_id FROM (
SELECT d.channel_id FROM deliveries d`+s.DB.index("idx_deliveries_due")+` JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND c.enabled=1 AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?)
UNION ALL
SELECT d.channel_id FROM deliveries d`+s.DB.index("idx_deliveries_test_due")+` JOIN channels c ON c.id=d.channel_id JOIN messages m ON m.id=d.message_id
WHERE c.archived_at_ms IS NULL AND (c.blocked_until_ms IS NULL OR c.blocked_until_ms<=?) AND d.kind='test' AND d.status IN ('pending','retry') AND d.available_at_ms<=? AND d.attempt_count<d.max_attempts AND (m.expires_at_ms IS NULL OR m.expires_at_ms>?))`, millis(now), millis(now), millis(now), millis(now), millis(now), millis(now))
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

// 两种数据库共用语句与行数约束，SQLite 逐条执行，PostgreSQL 分批发送。
type queueStatement struct {
	query   string
	args    []any
	missing error // 非空表示每条结果必须恰好更新一行，否则整批回滚。
	stmt    *sql.Stmt
}

func (s QueueStore) completionWrites(items []queue.Completion, refill bool) []queueStatement {
	if len(items) == 0 {
		return nil
	}
	// 调度器保留领取时的消息 ID。写回时与租约一同校验，随后 PostgreSQL
	// 可直接锁定和汇总消息。仅提供投递 ID 的调用方仍按投递反查。
	var messageIDs []string
	if s.DB.Postgres() {
		messageIDs = make([]string, 0, len(items))
	}
	// 整批成功时状态和重试字段相同，用固定 SQL 常量代替逐行传参。
	// 仍保留各平台返回的状态码、响应摘要、消息编号和每条尝试的耗时。
	shape := completionShape{n: len(items), success: true}
	deliveryCols, attemptCols := 6, 9
	for i := range items {
		if items[i].Outcome != "success" || items[i].Retryable || !items[i].RetryAfter.IsZero() {
			shape.success = false
			deliveryCols, attemptCols = 10, 12
			break
		}
	}
	deliveries := make([]any, 0, deliveryCols*len(items))
	attempts := make([]any, 0, attemptCols*len(items))
	var latest int64
	for i := range items {
		item := &items[i]
		finished := millis(item.FinishedAt)
		latest = max(latest, finished)
		if messageIDs != nil && item.MessageID != "" {
			messageIDs = append(messageIDs, item.MessageID)
		}
		providerID := providerText(item.ProviderMessageID)
		code, message := providerText(item.ErrorCode), safeError(item.ErrorMessage)
		if shape.success {
			deliveries = append(deliveries, item.DeliveryID, item.LeaseToken, finished, providerID, item.HTTPStatus, item.MessageID)
			attempts = append(attempts, item.ProviderDurationMS, item.DeliveryID, item.LeaseToken, finished, item.HTTPStatus, code, providerID, message, safeExcerpt(item.ResponseExcerpt))
			continue
		}
		status := "dead"
		var available, retryAfter any
		attemptCode, attemptMessage := code, message
		if item.Outcome == "success" {
			status, code, message = "succeeded", "", ""
		} else if item.Outcome == "retry" {
			status, available = "retry", millis(item.AvailableAt)
		}
		if !item.RetryAfter.IsZero() {
			retryAfter = millis(item.RetryAfter)
		}
		deliveries = append(deliveries, item.DeliveryID, item.LeaseToken, status, available, finished, providerID, code, message, item.HTTPStatus, item.MessageID)
		attempts = append(attempts, item.ProviderDurationMS, item.DeliveryID, item.LeaseToken, finished, item.Outcome, boolInt(item.Retryable), retryAfter, item.HTTPStatus, attemptCode, providerID, attemptMessage, safeExcerpt(item.ResponseExcerpt))
	}
	queries, ok := s.DB.queueQueries.complete[shape]
	if !ok {
		queries = s.buildCompletionSQL(shape)
	}
	writes := make([]queueStatement, 0, 6)
	if s.DB.Postgres() {
		if lock := completionChannelLock(items, refill); lock.query != "" {
			writes = append(writes, lock)
		}
	}
	writes = append(writes,
		queueStatement{query: queries.delivery, args: deliveries, missing: queue.ErrStaleLease},
		queueStatement{query: queries.attempt, args: attempts, missing: sql.ErrNoRows})
	for _, item := range items {
		if item.PersistHealth || item.Outcome != "success" {
			writes = append(writes, channelHealthWrite(item))
		}
	}
	if len(messageIDs) == len(items) {
		return append(writes, queueStatement{query: pgLockClaimedMessages, args: []any{messageIDs}},
			queueStatement{query: pgReconcileClaimedMessages, args: []any{latest, messageIDs}})
	}
	ids := make([]any, 1, len(items)+1)
	for i := range items {
		ids = append(ids, items[i].DeliveryID)
	}
	if s.DB.Postgres() {
		writes = append(writes, queueStatement{query: queries.lock, args: ids[1:]})
	}
	ids[0] = latest
	return append(writes, queueStatement{query: queries.reconcile, args: ids})
}

func (s QueueStore) buildCompletionSQL(shape completionShape) completionSQL {
	n := shape.n
	deliveryRow, attemptRow := "(?,?,?,?,?,?,?,?,?,?)", "(?,?,?,?,?,?,?,?,?,?,?,?)"
	if shape.success {
		deliveryRow = "(?,?,'succeeded',CAST(NULL AS BIGINT),CAST(? AS BIGINT),?,'','',CAST(? AS INTEGER),?)"
		attemptRow = "(CAST(? AS BIGINT),?,?,CAST(? AS BIGINT),'success',0,CAST(NULL AS BIGINT),CAST(? AS INTEGER),?,?,?,?)"
	} else if s.DB.Postgres() {
		// VALUES 作为独立临时表时不能从目标列推断类型，尤其是整批都为 NULL 的列。
		deliveryRow = "(?,?,?,?::bigint,?::bigint,?,?,?,?::integer,?)"
		attemptRow = "(?::bigint,?,?,?::bigint,?,?::integer,?::bigint,?::integer,?,?,?,?)"
	}
	deliveryUpdate := `WITH b(did,token,state,available,finished,provider_id,code,message,http,mid) AS (VALUES ` + valueRows(deliveryRow, n) + `)
            UPDATE deliveries SET status=b.state,available_at_ms=coalesce(b.available,available_at_ms),
                lease_owner=NULL,lease_token=NULL,lease_until_ms=NULL,
                completed_at_ms=CASE WHEN b.state!='retry' THEN b.finished END,
                provider_message_id=nullif(b.provider_id,''),last_error_code=nullif(b.code,''),
                last_error_message=nullif(b.message,''),last_http_status=nullif(b.http,0),updated_at_ms=b.finished
            FROM b WHERE id=b.did AND status='processing' AND lease_token=b.token AND lease_until_ms>b.finished AND (b.mid='' OR message_id=b.mid)`
	attemptUpdate := `WITH b(provider_ms,did,token,finished,state,can_retry,after_ms,http,code,provider_id,message,excerpt) AS (VALUES ` + valueRows(attemptRow, n) + `)
            UPDATE delivery_attempts SET provider_duration_ms=b.provider_ms,finished_at_ms=b.finished,duration_ms=b.finished-started_at_ms,
                outcome=b.state,retryable=b.can_retry,retry_after_ms=b.after_ms,http_status=nullif(b.http,0),
                provider_code=nullif(b.code,''),provider_message_id=nullif(b.provider_id,''),
                error_message=nullif(b.message,''),response_excerpt=nullif(b.excerpt,'')
            FROM b WHERE delivery_id=b.did AND lease_token=b.token AND outcome='running'`
	q := completionSQL{delivery: deliveryUpdate, attempt: attemptUpdate, reconcile: s.DB.reconcileSQL(n)}
	if s.DB.Postgres() {
		q = postgresCompletionSQL(q, n)
	}
	return q
}

// 停用通道和入队都先锁通道，再变更任务和计数。写回也按此顺序取锁，
// 避免持有设备行或计数行时再等待通道。同通道纯成功且无需补领时不额外查询。
func completionChannelLock(items []queue.Completion, refill bool) queueStatement {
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
		return queueStatement{}
	}
	lock := " FOR SHARE"
	if write {
		lock = " FOR NO KEY UPDATE"
	}
	return queueStatement{query: `SELECT id FROM channels WHERE id IN (` + valueRows("?", len(ids)) + `) ORDER BY id` + lock, args: ids}
}

func valueRows(row string, n int) string {
	return strings.TrimSuffix(strings.Repeat(row+",", n), ",")
}

func channelHealthWrite(item queue.Completion) queueStatement {
	finished := millis(item.FinishedAt)
	if item.Outcome == "success" {
		// 已在途的成功请求不能提前解除同批或前一批触发的熔断与 Retry-After。
		return queueStatement{query: `UPDATE channels SET health_status='healthy',consecutive_failures=0,
                blocked_until_ms=CASE WHEN blocked_until_ms>? THEN blocked_until_ms END,
                last_success_at_ms=?,last_error_code=NULL,last_error_message=NULL,updated_at_ms=? WHERE id=?`,
			args: []any{finished, finished, finished, item.ChannelID}}
	}
	var blocked any
	if !item.BlockedUntil.IsZero() {
		blocked = millis(item.BlockedUntil)
	}
	return queueStatement{query: `UPDATE channels SET health_status=?,consecutive_failures=?,
	    blocked_until_ms=CASE WHEN CAST(? AS BIGINT) IS NULL THEN blocked_until_ms WHEN blocked_until_ms IS NULL OR blocked_until_ms<? THEN ? ELSE blocked_until_ms END,
	    last_error_at_ms=?,last_error_code=nullif(?,''),last_error_message=nullif(?,''),updated_at_ms=? WHERE id=?`,
		args: []any{item.HealthStatus, item.ConsecutiveFailures, blocked, blocked, blocked, finished, providerText(item.ErrorCode), safeError(item.ErrorMessage), finished, item.ChannelID}}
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
func pgMessageLock(n int) string {
	return `SELECT id FROM messages WHERE ` + pgMessageBatch(n) + ` ORDER BY id FOR NO KEY UPDATE`
}

func (d *Database) lockMessages(ctx context.Context, tx *sql.Tx, ids []any) error {
	if !d.Postgres() || len(ids) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, pgMessageLock(len(ids)), ids...)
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
