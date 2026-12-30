package storage

import (
	"github.com/luoye663/NotifyRelay/internal/ingest"
)

type bucketKey struct {
	target, key string
	start       int64
}

func digestKey(d *ingest.Digest) bucketKey {
	return bucketKey{d.Target.ID, d.AggregationKey, millis(d.WindowStart)}
}

type bucketItem struct {
	message  string
	sequence int
	created  int64
}

type bucketChange struct {
	id, status                       string
	channel, template                string
	end, created, updated            int64
	total, stored, dropped, maxItems int
	fresh                            bool
	removed                          int
	assigned, samples                []bucketItem
}

func newBucket(d *ingest.Digest, created int64) *bucketChange {
	return &bucketChange{id: d.ID, status: "open", end: millis(d.WindowEnd), channel: d.Target.ChannelID, template: d.Target.TemplateID, created: created, maxItems: d.Target.AggregateMaxItems, fresh: true}
}

func (p *ingestPlan) readBuckets(db *Database, reads []ingestSQL, keys map[bucketKey]struct{}) []ingestSQL {
	args := make([]any, 0, len(keys)*3)
	for key := range keys {
		args = append(args, key.target, key.key, key.start)
	}
	for len(args) > 0 {
		n := min(len(args)/3, 128)
		const columns = `b.route_target_id,b.aggregation_key,b.window_start_ms,b.id,b.status,b.window_end_ms,
                 b.item_count,b.stored_count,b.dropped_count,b.max_items`
		const match = `b.route_target_id=w.target AND b.aggregation_key=w.k AND b.window_start_ms=w.start_ms`
		from := `wanted w JOIN digest_buckets b ON ` + match + ` ORDER BY b.id` + db.forUpdate()
		if db.Postgres() && n > 1 {
			// 新库上缓存的哈希连接可能在表增长后继续扫描全部历史桶。先逐键查
			// 唯一索引，再按桶 ID 排序并依次锁定最新行，避免按随机输入顺序加锁。
			from = `(SELECT (SELECT b.id FROM digest_buckets b WHERE ` + match + `) AS id
                    FROM wanted w ORDER BY id) ids
                    CROSS JOIN LATERAL (SELECT ` + columns + ` FROM digest_buckets b WHERE b.id=ids.id FOR UPDATE) b`
		}
		query := `WITH wanted(target,k,start_ms) AS (VALUES ` + valueRows("(?,?,CAST(? AS BIGINT))", n) + `)
          SELECT ` + columns + ` FROM ` + from
		reads = append(reads, ingestSQL{query: query, args: args[:3*n], scan: p.readBucket})
		args = args[n*3:]
	}
	return append(reads, ingestSQL{query: `SELECT count(*) FROM digest_buckets WHERE status='open'`, scan: func(row scanner) error { return row.Scan(&p.open) }})
}

func (p *ingestPlan) readBucket(row scanner) error {
	var k bucketKey
	var b bucketChange
	if err := row.Scan(&k.target, &k.key, &k.start, &b.id, &b.status, &b.end, &b.total, &b.stored, &b.dropped, &b.maxItems); err != nil {
		return err
	}
	p.buckets[k] = &b
	return nil
}

// 所有归属关系都要保存。样本按接收顺序模拟溢出，优先淘汰旧样本，
// 再淘汰本批最早的样本，避免反复插入、删除最终不会保留的行。
func (b *bucketChange) append(message string, created int64, overflow string) {
	b.total++
	b.updated = created
	item := bucketItem{message, b.total, created}
	b.assigned = append(b.assigned, item)
	if b.stored < b.maxItems {
		b.stored++
	} else {
		b.dropped++
		if overflow != "drop_oldest_sample" {
			return
		}
		if b.stored > len(b.samples) {
			b.removed++
		} else {
			b.samples = b.samples[1:]
		}
	}
	b.samples = append(b.samples, item)
}

func (p *ingestPlan) writeBuckets(pg bool, writes []ingestSQL) []ingestSQL {
	buckets := insertRows{prefix: `INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,item_count,stored_count,dropped_count,max_items,created_at_ms,updated_at_ms) VALUES `, row: `(?,?,?,?,?,?,?,'open',?,?,?,?,?,?)`, maxRows: 64, postgres: pg}
	links := insertRows{prefix: `INSERT INTO message_digest_targets(message_id,bucket_id,route_target_id,created_at_ms) VALUES `, row: "(?,?,?,?)", maxRows: 128, postgres: pg}
	samples := insertRows{prefix: `INSERT INTO digest_bucket_items(bucket_id,message_id,sequence_no,created_at_ms) VALUES `, row: "(?,?,?,?)", maxRows: 128, postgres: pg}
	for key, b := range p.buckets {
		if len(b.assigned) == 0 {
			continue
		}
		if b.fresh {
			buckets.add(0, b.id, key.target, b.channel, b.template, key.key, key.start, b.end, b.total, b.stored, b.dropped, b.maxItems, b.created, b.updated)
		} else {
			writes = append(writes, ingestSQL{query: `UPDATE digest_buckets SET item_count=?,stored_count=?,dropped_count=?,updated_at_ms=? WHERE id=? AND status='open'`, args: []any{b.total, b.stored, b.dropped, b.updated, b.id}})
		}
		if b.removed > 0 {
			writes = append(writes, ingestSQL{query: `DELETE FROM digest_bucket_items WHERE bucket_id=? AND message_id IN
                (SELECT message_id FROM digest_bucket_items WHERE bucket_id=? ORDER BY sequence_no LIMIT ?)`, args: []any{b.id, b.id, b.removed}})
		}
		for _, item := range b.assigned {
			links.add(0, item.message, b.id, key.target, item.created)
		}
		for _, item := range b.samples {
			samples.add(0, b.id, item.message, item.sequence, item.created)
		}
	}
	buckets.flush()
	links.flush()
	samples.flush()
	writes = append(writes, buckets.statements...)
	writes = append(writes, links.statements...)
	return append(writes, samples.statements...)
}
