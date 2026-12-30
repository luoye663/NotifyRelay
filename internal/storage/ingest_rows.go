package storage

import (
	"encoding/json"
	"math/bits"

	"github.com/luoye663/NotifyRelay/internal/ingest"
)

const (
	messageInsert    = `INSERT INTO messages(id,api_token_id,token_name_snapshot,caller_ip,request_id,source,group_key,route_key,idempotency_key,idempotency_hash,title,content,content_format,level,url,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms) VALUES `
	messageRow       = `(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`
	deliveryInsert   = `INSERT INTO deliveries(id,message_id,channel_id,template_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,template_version,status,priority,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,retry_policy_id,message_expires_at_ms) VALUES `
	deliveryRow      = `(?,?,?,?,'normal',?,?,?,?,'pending',?,?,?,?,?,?,?,?,?)`
	maxIngestPayload = 1 << 20
)

var ingestHotSQL = func() []string {
	queries := []string{ingestCapacity, ingestChannels}
	for n := 1; n <= 64; n *= 2 {
		if n <= 32 {
			queries = append(queries, messageInsert+valueRows(messageRow, n))
		}
		queries = append(queries, deliveryInsert+valueRows(deliveryRow, n))
	}
	return queries
}()

// 控制每条语句的行数、参数数量和载荷。SQLite 尾批拆成二次幂形状，复用固定语句。
type insertRows struct {
	prefix, row             string
	maxRows                 int
	postgres                bool
	statements              []ingestSQL
	args                    []any
	count, bytes, remaining int
}

func (b *insertRows) add(size int, args ...any) {
	if b.count > 0 && (b.count >= b.maxRows || b.bytes+size > maxIngestPayload) {
		b.flush()
	}
	if b.args == nil {
		n := min(b.maxRows, b.remaining)
		if n == 0 {
			n = 8
		}
		if size > 0 {
			n = min(n, max(1, maxIngestPayload/size))
		}
		b.args = make([]any, 0, len(args)*n)
	}
	b.args = append(b.args, args...)
	if b.remaining > 0 {
		b.remaining--
	}
	b.count++
	b.bytes += size
}

func (b *insertRows) flush() {
	if b.count == 0 {
		return
	}
	columns := len(b.args) / b.count
	for b.count > 0 {
		n := b.count
		if !b.postgres {
			n = 1 << (bits.Len(uint(n)) - 1)
		}
		args := b.args[:n*columns]
		if arrays, ok := pgIngestArrays[b.prefix]; ok && b.postgres && n >= 8 {
			b.statements = append(b.statements, arrays.statement(args, n))
		} else {
			query := b.prefix + valueRows(b.row, n)
			b.statements = append(b.statements, ingestSQL{query: query, args: args})
		}
		b.args = b.args[n*columns:]
		b.count -= n
	}
	b.args = nil
	b.bytes = 0
}

func (p *ingestPlan) writes(pg bool) []ingestSQL {
	messages := insertRows{prefix: messageInsert, row: messageRow, maxRows: 32, postgres: pg}
	deliveries := insertRows{prefix: deliveryInsert, row: deliveryRow, maxRows: 64, postgres: pg}
	if pg {
		// 让常规合批的一对一消息和投递各用一条语句。大载荷和超过合批
		// 上限的原子请求仍会拆分语句，在同一事务内写入。
		messages.maxRows, deliveries.maxRows = ingest.MaxInternalMessages, ingest.MaxInternalMessages
	}
	messages.remaining = len(p.messages)
	for _, entry := range p.messages {
		deliveries.remaining += len(entry.message.Deliveries)
	}
	for _, entry := range p.messages {
		cmd, m := entry.command, entry.message
		in := &m.Input
		// 常规请求在准备协程完成编码。保留内部调用方直接构造 PreparedMessage 的入口。
		tags, metadata, matched := m.TagsJSON, in.MetadataJSON, m.MatchedRulesJSON
		if tags == "" {
			tags = encoded(in.Tags)
		}
		if metadata == "" {
			metadata = encoded(in.Metadata)
		}
		if matched == "" {
			matched = encoded(m.MatchedRules)
		}
		created, scheduled := millis(in.Created), millis(in.Scheduled)
		expires := nullableMillis(in.ExpiresAt)
		size := len(in.Content) + len(in.Title) + len(in.URL) + len(tags) + len(metadata) + len(matched)
		messages.add(size, m.ID, cmd.Auth.ID, cmd.Auth.Name, cmd.CallerIP, m.RequestID, in.Source, in.GroupKey, in.RouteKey, nullString(in.IdempotencyKey), nullString(in.IdempotencyHash), in.Title, in.Content, in.ContentFormat, in.Level, in.URL, tags, metadata, matched, m.Status, scheduled, expires, created, created)
		for i := range m.Deliveries {
			d := &m.Deliveries[i]
			t := &d.Target
			deliveries.add(len(d.PayloadJSON), d.ID, m.ID, t.ChannelID, t.TemplateID, t.Channel.Name, t.Channel.ProviderType, t.Channel.ConfigVersion, t.Template.Version, t.DeliveryPriority, d.PayloadJSON, d.PayloadHash, d.MaxAttempts, scheduled, created, created, p.policy, expires)
		}
		for i := range m.Digests {
			d := &m.Digests[i]
			p.buckets[digestKey(d)].append(m.ID, created, d.Target.AggregateOverflow)
		}
	}
	messages.flush()
	deliveries.flush()
	writes := append(messages.statements, deliveries.statements...)
	if len(p.buckets) > 0 {
		writes = p.writeBuckets(pg, writes)
	}
	return writes
}

func encoded(value any) string {
	raw, _ := json.Marshal(value)
	return string(raw)
}
