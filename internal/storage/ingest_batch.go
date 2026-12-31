package storage

import (
	"context"
	"errors"

	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/management"
)

type identity struct{ token, key string }
type priorMessage struct {
	hash   string
	result ingest.MessageResult
}
type newMessage struct {
	command *ingest.PreparedCommand
	message *ingest.PreparedMessage
}

// 一次事务只读取一次共享状态。命令通过全部校验后，后续命令才能看到新增的键、容量和桶。
type ingestPlan struct {
	settings      management.Settings
	pending, open int
	policy        string
	enabled       map[string]bool
	known         map[identity]priorMessage
	buckets       map[bucketKey]*bucketChange
	messages      []newMessage
}

const ingestCapacity = `SELECT pending_retry_count,(SELECT id FROM retry_policies WHERE active=1) FROM delivery_queue_counters WHERE id=1`
const ingestChannels = `SELECT id,enabled FROM channels WHERE archived_at_ms IS NULL AND id IN(SELECT value FROM json_each(?)) ORDER BY id`
const ingestSavepoint = "SAVEPOINT ingest_commands"

func (s IngestStore) Persist(ctx context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	results := make([]ingest.Result, len(commands))
	valid := 0
	for i := range commands {
		results[i].Err = commands[i].Err
		if commands[i].Err == nil {
			valid++
		}
	}
	if valid == 0 {
		return results
	}
	settings, err := s.ingestSettings(ctx)
	if err == nil {
		plan, reads := s.preparePlan(commands, settings)
		if valid > 1 {
			reads = append(reads, ingestSQL{query: ingestSavepoint})
		}
		err = s.DB.ingestTx(ctx, reads, func(tx ingestTx) error {
			err := plan.persist(ctx, tx, commands, results)
			if err == nil || valid == 1 {
				return err
			}
			// SQL 约束异常只影响对应请求。先撤销整组，再在原事务中按接收顺序隔离，
			// 每个请求重新读取状态，避免复用已回滚的幂等键和计数。
			if err = tx.rollbackGroup(ctx, err); err != nil {
				return err
			}
			for i := range commands {
				if commands[i].Err != nil {
					continue
				}
				one := commands[i : i+1]
				retry, queries := s.preparePlan(one, settings)
				if err = tx.run(ctx, queries); err != nil {
					return err
				}
				if err = retry.persist(ctx, tx, one, results[i:i+1]); err != nil {
					if rollbackErr := tx.rollbackGroup(ctx, err); rollbackErr != nil {
						return rollbackErr
					}
					results[i] = ingest.Result{Err: err}
				}
				// 释放旧保存点后再创建，失败回滚不能撤销前面已经成功的命令。
				if err = tx.run(ctx, []ingestSQL{{query: "RELEASE SAVEPOINT ingest_commands"}, {query: ingestSavepoint}}); err != nil {
					return err
				}
			}
			return nil
		})
	}
	if err != nil {
		for i := range results {
			if commands[i].Err == nil {
				results[i] = ingest.Result{Err: err}
			}
		}
	}
	return results
}

func (s IngestStore) preparePlan(commands []ingest.PreparedCommand, settings management.Settings) (*ingestPlan, []ingestSQL) {
	p := &ingestPlan{settings: settings, enabled: make(map[string]bool), known: make(map[identity]priorMessage), buckets: make(map[bucketKey]*bucketChange)}
	var channels []string
	keys := map[identity]struct{}{}
	buckets := map[bucketKey]struct{}{}
	addChannel := func(id string) {
		if _, ok := p.enabled[id]; !ok {
			channels = append(channels, id)
			p.enabled[id] = false
		}
	}
	for i := range commands {
		cmd := &commands[i]
		if cmd.Err != nil {
			continue
		}
		for j := range cmd.Messages {
			m := &cmd.Messages[j]
			if k := m.Input.IdempotencyKey; k != "" {
				keys[identity{cmd.Auth.ID, k}] = struct{}{}
			}
			for k := range m.Deliveries {
				addChannel(m.Deliveries[k].Target.ChannelID)
			}
			for k := range m.Digests {
				d := &m.Digests[k]
				addChannel(d.Target.ChannelID)
				buckets[digestKey(d)] = struct{}{}
			}
		}
	}
	reads := []ingestSQL{{query: ingestCapacity, scan: func(row scanner) error { return row.Scan(&p.pending, &p.policy) }}}
	if len(channels) > 0 {
		query := ingestChannels
		if s.DB.Postgres() {
			// addChannel 已去重。按数据库的排序规则依次取共享锁，避免按请求的
			// 随机顺序加锁，也避免小批次的通用计划随着通道数增长退化为全表扫描。
			query = `SELECT c.id,c.enabled FROM (SELECT ` + pgIngestChannelIDs + ` AS cid ORDER BY cid) ids
                CROSS JOIN LATERAL (SELECT id,enabled FROM channels WHERE id=ids.cid AND archived_at_ms IS NULL FOR SHARE) c`
		}
		reads = append(reads, ingestSQL{query: query, args: []any{s.channelIDParam(channels)}, scan: func(row scanner) error {
			var id string
			var enabled int
			if err := row.Scan(&id, &enabled); err != nil {
				return err
			}
			p.enabled[id] = enabled == 1
			return nil
		}})
	}
	if len(keys) > 0 {
		args := make([]any, 0, 2*len(keys))
		for key := range keys {
			args = append(args, key.token, key.key)
		}
		// 必须同时匹配令牌和幂等键。同一键最多命中一条消息。PostgreSQL 新库
		// 可能缓存扫描全表的哈希连接，相关子查询限制每个键只取一行，
		// 让表增长且统计信息尚未刷新时也能沿复合唯一索引点查。
		const match = `m.api_token_id=w.token AND m.idempotency_key=w.k AND m.idempotency_key IS NOT NULL`
		lookup := `JOIN messages m ON ` + match
		if s.DB.Postgres() {
			lookup = `CROSS JOIN LATERAL (SELECT id,idempotency_hash,status FROM messages m WHERE ` + match + ` LIMIT 1) m`
		}
		for len(args) > 0 {
			n := min(len(args)/2, 256)
			reads = append(reads, ingestSQL{query: `WITH wanted(token,k) AS (VALUES ` + valueRows("(?,?)", n) + `)
                SELECT w.token,w.k,m.id,coalesce(m.idempotency_hash,''),m.status,
                    (SELECT count(*) FROM deliveries d WHERE d.message_id=m.id),
                    (SELECT count(*) FROM message_digest_targets t WHERE t.message_id=m.id)
                FROM wanted w ` + lookup, args: args[:2*n], scan: p.readKey})
			args = args[2*n:]
		}
	}
	if len(buckets) > 0 {
		reads = p.readBuckets(s.DB, reads, buckets)
	}
	return p, reads
}

func (p *ingestPlan) readKey(row scanner) error {
	var k identity
	var prev priorMessage
	result := &prev.result
	if err := row.Scan(&k.token, &k.key, &result.MessageID, &prev.hash, &result.Status, &result.DeliveryCount, &result.DigestTargetCount); err != nil {
		return err
	}
	p.known[k] = prev
	return nil
}

func (p *ingestPlan) persist(ctx context.Context, tx ingestTx, commands []ingest.PreparedCommand, results []ingest.Result) error {
	if p.policy == "" {
		return errors.New("missing ingest capacity or retry policy")
	}
	for i := range commands {
		if commands[i].Err == nil {
			results[i] = p.add(&commands[i])
		}
	}
	if len(p.messages) == 0 {
		return nil
	}
	return tx.run(ctx, p.writes(tx.db.Postgres()))
}

func (p *ingestPlan) add(cmd *ingest.PreparedCommand) ingest.Result {
	result := ingest.Result{Messages: make([]ingest.MessageResult, len(cmd.Messages))}
	pending := p.pending
	offset := len(p.messages)
	var keys map[identity]priorMessage
	var buckets map[bucketKey]*bucketChange
	reject := func(err error) ingest.Result {
		p.messages = p.messages[:offset]
		return ingest.Result{Err: err}
	}
	for i := range cmd.Messages {
		m := &cmd.Messages[i]
		key := identity{cmd.Auth.ID, m.Input.IdempotencyKey}
		if key.key != "" {
			prev, ok := p.known[key]
			if !ok {
				prev, ok = keys[key]
			}
			if ok {
				if prev.hash != m.Input.IdempotencyHash {
					return reject(ingest.ErrIdempotencyConflict)
				}
				prev.result.Deduplicated = true
				result.Messages[i] = prev.result
				continue
			}
		}
		if err := p.filter(m, cmd.Auth.RejectIfNoRoute); err != nil {
			return reject(err)
		}
		pending += len(m.Deliveries)
		if pending > p.settings.MaxPendingDeliveries {
			return reject(ingest.ErrProtected)
		}
		for j := range m.Digests {
			d := &m.Digests[j]
			k := digestKey(d)
			bucket := p.buckets[k]
			if bucket == nil {
				bucket = buckets[k]
			}
			if bucket == nil {
				if buckets == nil {
					buckets = make(map[bucketKey]*bucketChange)
				}
				bucket = newBucket(d, millis(m.Input.Created))
				buckets[k] = bucket
			}
			if bucket.status != "open" || millis(m.Input.Created) >= bucket.end {
				return reject(ingest.ErrDigestWindowClosed)
			}
			if p.open+len(buckets) > p.settings.MaxOpenDigestBuckets && len(buckets) > 0 {
				return reject(ingest.ErrProtected)
			}
		}
		result.Messages[i] = ingest.MessageResult{MessageID: m.ID, Status: m.Status, DeliveryCount: len(m.Deliveries), DigestTargetCount: len(m.Digests)}
		if key.key != "" {
			if keys == nil {
				keys = make(map[identity]priorMessage)
			}
			keys[key] = priorMessage{m.Input.IdempotencyHash, result.Messages[i]}
		}
		p.messages = append(p.messages, newMessage{cmd, m})
	}
	p.pending = pending
	p.open += len(buckets)
	for k, v := range keys {
		p.known[k] = v
	}
	for k, b := range buckets {
		p.buckets[k] = b
	}
	return result
}

func (p *ingestPlan) filter(m *ingest.PreparedMessage, reject bool) error {
	// 通道快照在同一写事务中已加锁。按原次序压缩，保持直发错误和路由跳过语义。
	deliveries := m.Deliveries[:0]
	for i := range m.Deliveries {
		d := &m.Deliveries[i]
		if p.enabled[d.Target.ChannelID] {
			deliveries = append(deliveries, *d)
		} else if d.Target.Direct {
			return ingest.ErrChannelDisabled
		}
	}
	m.Deliveries = deliveries
	digests := m.Digests[:0]
	for i := range m.Digests {
		d := &m.Digests[i]
		if p.enabled[d.Target.ChannelID] {
			digests = append(digests, *d)
		}
	}
	m.Digests = digests
	switch {
	case len(deliveries) > 0:
		m.Status = "routed"
	case len(digests) > 0:
		m.Status = "aggregated"
	case reject:
		return ingest.ErrNoRoute
	default:
		m.Status = "no_route"
	}
	return nil
}
