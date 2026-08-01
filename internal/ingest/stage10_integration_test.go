package ingest_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/auth"
	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/ingest"
	"github.com/yourname/notifyrelay/internal/providers/builtin"
	"github.com/yourname/notifyrelay/internal/routing"
	storage "github.com/yourname/notifyrelay/internal/storage/sqlite"
	"github.com/yourname/notifyrelay/internal/templates"
)

func TestDigestConcurrent1500CountOnlyAndIdempotency(t *testing.T) {
	db, writer, token, now := stage10Writer(t, 10000, "count_only", 100)
	var wg sync.WaitGroup
	errorsCh := make(chan error, 1500)
	for index := 0; index < 1500; index++ {
		wg.Add(1)
		go func(index int) {
			defer wg.Done()
			result := submitResult(writer, token, []ingest.MessageInput{{Title: fmt.Sprintf("event-%04d", index), Content: "body", RouteKey: "digest", Metadata: map[string]any{"service": "api"}, ScheduledAt: &now}})
			if result.Err != nil {
				errorsCh <- result.Err
			}
		}(index)
	}
	wg.Wait()
	close(errorsCh)
	for err := range errorsCh {
		t.Fatalf("concurrent submit: %v", err)
	}
	var total, stored, dropped, links, samples int
	if err := db.Read.QueryRow(`SELECT item_count,stored_count,dropped_count,(SELECT count(*) FROM message_digest_targets),(SELECT count(*) FROM digest_bucket_items) FROM digest_buckets`).Scan(&total, &stored, &dropped, &links, &samples); err != nil {
		t.Fatal(err)
	}
	if total != 1500 || stored != 100 || dropped != 1400 || links != 1500 || samples != 100 {
		t.Fatalf("counts total=%d stored=%d dropped=%d links=%d samples=%d", total, stored, dropped, links, samples)
	}
	idempotent := []ingest.MessageInput{{Title: "once", Content: "body", RouteKey: "digest", Metadata: map[string]any{"service": "api"}, IdempotencyKey: "only-once", ScheduledAt: &now}}
	first := submit(t, writer, token, idempotent)
	second := submit(t, writer, token, idempotent)
	if !second.Messages[0].Deduplicated || second.Messages[0].MessageID != first.Messages[0].MessageID {
		t.Fatalf("idempotency result=%#v", second)
	}
	if err := db.Read.QueryRow(`SELECT item_count FROM digest_buckets`).Scan(&total); err != nil || total != 1501 {
		t.Fatalf("idempotent count=%d err=%v", total, err)
	}
}

func TestDigestDropOldestHasStableLatestSampleSequence(t *testing.T) {
	db, writer, token, now := stage10Writer(t, 10000, "drop_oldest_sample", 3)
	for index := 1; index <= 5; index++ {
		submit(t, writer, token, []ingest.MessageInput{{Title: fmt.Sprintf("event-%d", index), Content: "body", RouteKey: "digest", Metadata: map[string]any{"service": "api"}, ScheduledAt: &now}})
	}
	rows, err := db.Read.Query(`SELECT i.sequence_no,m.title FROM digest_bucket_items i JOIN messages m ON m.id=i.message_id ORDER BY i.sequence_no`)
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	var got []string
	for rows.Next() {
		var sequence int
		var title string
		if err := rows.Scan(&sequence, &title); err != nil {
			t.Fatal(err)
		}
		got = append(got, fmt.Sprintf("%d:%s", sequence, title))
	}
	if fmt.Sprint(got) != "[3:event-3 4:event-4 5:event-5]" {
		t.Fatalf("samples=%v", got)
	}
	var total, stored, dropped int
	_ = db.Read.QueryRow(`SELECT item_count,stored_count,dropped_count FROM digest_buckets`).Scan(&total, &stored, &dropped)
	if total != 5 || stored != 3 || dropped != 2 {
		t.Fatalf("counts=%d/%d/%d", total, stored, dropped)
	}
}

func TestDigestMaxOpenAtomicRaceAndClosedWindow(t *testing.T) {
	db, writer, token, now := stage10Writer(t, 1, "count_only", 10)
	batch := submitResult(writer, token, []ingest.MessageInput{
		{Content: "one", RouteKey: "digest", Metadata: map[string]any{"service": "one"}, ScheduledAt: &now},
		{Content: "two", RouteKey: "digest", Metadata: map[string]any{"service": "two"}, ScheduledAt: &now},
	})
	if !errors.Is(batch.Err, ingest.ErrProtected) {
		t.Fatalf("atomic limit error=%v", batch.Err)
	}
	var count int
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&count)
	if count != 0 {
		t.Fatalf("atomic batch left %d messages", count)
	}

	results := make(chan ingest.Result, 2)
	for _, key := range []string{"one", "two"} {
		go func(key string) {
			results <- submitResult(writer, token, []ingest.MessageInput{{Content: key, RouteKey: "digest", Metadata: map[string]any{"service": key}, ScheduledAt: &now}})
		}(key)
	}
	one, two := <-results, <-results
	if (one.Err == nil) == (two.Err == nil) || (!errors.Is(one.Err, ingest.ErrProtected) && !errors.Is(two.Err, ingest.ErrProtected)) {
		t.Fatalf("race results=%v/%v", one.Err, two.Err)
	}
	var openKey string
	if err := db.Read.QueryRow(`SELECT aggregation_key FROM digest_buckets WHERE status='open'`).Scan(&openKey); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`UPDATE digest_buckets SET status='processing',lease_token='claimed',lease_until_ms=?`, now.Add(time.Minute).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	before := 0
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&before)
	late := submitResult(writer, token, []ingest.MessageInput{{Content: "late", RouteKey: "digest", Metadata: map[string]any{"service": openKey}, ScheduledAt: &now}})
	if !errors.Is(late.Err, ingest.ErrDigestWindowClosed) {
		t.Fatalf("late error=%v", late.Err)
	}
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&count)
	if count != before {
		t.Fatalf("late message persisted: before=%d after=%d", before, count)
	}
}

func stage10Writer(t *testing.T, maxOpen int, overflow string, maxItems int) (*storage.Database, *ingest.Writer, auth.APIToken, time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 8, 1, 0, 0, 2, 345000000, time.UTC)
	seedIngestFixtures(t, db, now)
	if _, err := db.Write.Exec(`UPDATE routing_rule_targets SET aggregate_key_template='{{ metadata "service" }}',aggregate_overflow=?,aggregate_max_items=? WHERE id='target-digest'`, overflow, maxItems); err != nil {
		t.Fatal(err)
	}
	registry := routing.NewRegistry(storage.RouteStore{DB: db})
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db, MaxOpenDigestBuckets: maxOpen}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), ingest.QueueCapacity)
	t.Cleanup(func() { _ = writer.Close(context.Background()) })
	token := auth.APIToken{ID: "token", Scopes: []string{"messages:send"}, RatePerSecond: 100000, Burst: 100000}
	return db, writer, token, now
}
