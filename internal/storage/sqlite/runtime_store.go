package sqlite

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/yourname/notifyrelay/internal/management"
	"github.com/yourname/notifyrelay/internal/observability"
)

type RuntimeStore struct{ DB *Database }

func (s RuntimeStore) RecordRuntimeSample(ctx context.Context, sample observability.RuntimeSample, retainAfter time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO runtime_metric_samples(sampled_at_ms,memory_rss_bytes,memory_heap_bytes,cpu_percent,gc_cycles,gc_pause_ns) VALUES(?,?,?,?,?,?) ON CONFLICT(sampled_at_ms) DO UPDATE SET memory_rss_bytes=excluded.memory_rss_bytes,memory_heap_bytes=excluded.memory_heap_bytes,cpu_percent=excluded.cpu_percent,gc_cycles=excluded.gc_cycles,gc_pause_ns=excluded.gc_pause_ns`, sample.SampledAt.UnixMilli(), sample.MemoryRSSBytes, sample.MemoryHeapBytes, sample.CPUPercent, sample.GCCycles, sample.GCPauseNS); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `DELETE FROM runtime_metric_samples WHERE sampled_at_ms<?`, retainAfter.UnixMilli())
		return err
	})
}

func (s RuntimeStore) RuntimeHistory(ctx context.Context, since time.Time, bucket time.Duration) ([]observability.RuntimeSample, error) {
	bucketMS := max(int64(1), bucket.Milliseconds())
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT (sampled_at_ms/?)*?,avg(memory_rss_bytes),avg(memory_heap_bytes),avg(cpu_percent),sum(gc_cycles),sum(gc_pause_ns) FROM runtime_metric_samples WHERE sampled_at_ms>=? GROUP BY sampled_at_ms/? ORDER BY sampled_at_ms`, bucketMS, bucketMS, since.UnixMilli(), bucketMS)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []observability.RuntimeSample{}
	for rows.Next() {
		var sample observability.RuntimeSample
		var sampledAt int64
		var rss, heap float64
		var gcCycles, gcPause uint64
		if err := rows.Scan(&sampledAt, &rss, &heap, &sample.CPUPercent, &gcCycles, &gcPause); err != nil {
			return nil, err
		}
		sample.SampledAt = time.UnixMilli(sampledAt).UTC()
		sample.MemoryRSSBytes, sample.MemoryHeapBytes = uint64(rss), uint64(heap)
		sample.GCCycles, sample.GCPauseNS = uint32(gcCycles), gcPause
		result = append(result, sample)
	}
	return result, rows.Err()
}

func (s RuntimeStore) LatestRuntimeSample(ctx context.Context) (observability.RuntimeSample, error) {
	var sample observability.RuntimeSample
	var sampledAt int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT sampled_at_ms,memory_rss_bytes,memory_heap_bytes,cpu_percent,gc_cycles,gc_pause_ns FROM runtime_metric_samples ORDER BY sampled_at_ms DESC LIMIT 1`).Scan(&sampledAt, &sample.MemoryRSSBytes, &sample.MemoryHeapBytes, &sample.CPUPercent, &sample.GCCycles, &sample.GCPauseNS)
	if errors.Is(err, sql.ErrNoRows) {
		return sample, management.ErrNotFound
	}
	if err == nil {
		sample.SampledAt = time.UnixMilli(sampledAt).UTC()
	}
	return sample, err
}
