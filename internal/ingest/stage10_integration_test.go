package ingest_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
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

func TestDigestMixedRetriesAcrossLookupBatches(t *testing.T) {
	// 重试和新增同时跨过幂等键的 256 条分组与摘要桶的 128 条分组。
	// 现有桶只能多记一次，缺失的桶仍能创建，返回结果保持输入顺序。
	const existing = 129
	db, writer, token, now := stage10Writer(t, existing+1, "count_only", 10)
	message := func(i int, key string) ingest.MessageInput {
		return ingest.MessageInput{
			RouteKey: "digest", ScheduledAt: &now, Content: key, IdempotencyKey: fmt.Sprintf("%s-%d", key, i),
			Metadata: map[string]any{"service": fmt.Sprintf("service-%d", i)},
		}
	}
	var initial, mixed []ingest.MessageInput
	for i := range existing {
		first := message(i, "first")
		initial = append(initial, first)
		mixed = append(mixed, first, message(i, "second"))
	}
	mixed = append(mixed, message(existing, "new"))
	first := submit(t, writer, token, initial)
	second := submit(t, writer, token, mixed)
	for i, result := range second.Messages {
		retry := i < 2*existing && i%2 == 0
		if result.Deduplicated != retry || result.DigestTargetCount != 1 || (retry && result.MessageID != first.Messages[i/2].MessageID) {
			t.Fatalf("result %d: %+v", i, result)
		}
	}
	var buckets, pairs, links int
	err := db.Read.QueryRow(`SELECT count(*),sum(CASE WHEN item_count=2 THEN 1 ELSE 0 END),
                    (SELECT count(*) FROM message_digest_targets) FROM digest_buckets`).Scan(&buckets, &pairs, &links)
	if err != nil || buckets != existing+1 || pairs != existing || links != 2*existing+1 {
		t.Fatalf("buckets=%d pairs=%d links=%d err=%v", buckets, pairs, links, err)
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

func TestDigestZeroLateToleranceUsesStoredWindowEnd(t *testing.T) {
	db, writer, token, now := stage10Writer(t, 10000, "count_only", 10)
	current := func(key, content string) ingest.MessageInput {
		return ingest.MessageInput{Content: content, RouteKey: "digest", Metadata: map[string]any{"service": key}, ScheduledAt: &now}
	}
	submit(t, writer, token, []ingest.MessageInput{current("manual", "first")})
	submit(t, writer, token, []ingest.MessageInput{current("manual", "future open joins")})
	var bucketID string
	var count int
	if err := db.Read.QueryRow(`SELECT id,item_count FROM digest_buckets WHERE aggregation_key='manual'`).Scan(&bucketID, &count); err != nil || count != 2 {
		t.Fatalf("future open count=%d id=%q err=%v", count, bucketID, err)
	}
	service := digest.NewService(storage.DigestStore{DB: db}, clock.Fixed{Time: now})
	if err := service.Close(context.Background(), bucketID, digest.Actor{ID: "admin"}); err != nil {
		t.Fatal(err)
	}
	assertDigestClosedWithoutCountChange(t, db, writer, token, current("manual", "after close"), "manual", 2)

	submit(t, writer, token, []ingest.MessageInput{current("expired", "before expiry")})
	if _, err := db.Write.Exec(`UPDATE digest_buckets SET window_end_ms=? WHERE aggregation_key='expired'`, now.Add(-time.Millisecond).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	assertDigestClosedWithoutCountChange(t, db, writer, token, current("expired", "expired unclaimed"), "expired", 1)

	oldScheduled := now.Add(-5 * time.Second)
	old := ingest.MessageInput{Content: "new old window", RouteKey: "digest", Metadata: map[string]any{"service": "old"}, ScheduledAt: &oldScheduled}
	result := submitResult(writer, token, []ingest.MessageInput{old})
	if !errors.Is(result.Err, ingest.ErrDigestWindowClosed) {
		t.Fatalf("new old window error=%v", result.Err)
	}
	if err := db.Read.QueryRow(`SELECT count(*) FROM digest_buckets WHERE aggregation_key='old'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("old window buckets=%d err=%v", count, err)
	}
	var messagesBefore, messagesAfter int
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&messagesBefore)
	atomic := submitResult(writer, token, []ingest.MessageInput{current("atomic-valid", "must roll back"), old})
	if !errors.Is(atomic.Err, ingest.ErrDigestWindowClosed) {
		t.Fatalf("atomic late error=%v", atomic.Err)
	}
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&messagesAfter)
	if messagesAfter != messagesBefore {
		t.Fatalf("atomic late batch left messages before=%d after=%d", messagesBefore, messagesAfter)
	}
	if err := db.Read.QueryRow(`SELECT count(*) FROM digest_buckets WHERE aggregation_key='atomic-valid'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("atomic late batch left buckets=%d err=%v", count, err)
	}
	submit(t, writer, token, []ingest.MessageInput{current("normal", "current window")})
}

func TestDigestClaimGraceAcceptsInflightPreBoundaryAndSealsAtEnd(t *testing.T) {
	db, writer, token, created := stage10Writer(t, 10000, "count_only", 10)
	input := ingest.MessageInput{Content: "before", RouteKey: "digest", Metadata: map[string]any{"service": "grace"}, ScheduledAt: &created}
	submit(t, writer, token, []ingest.MessageInput{input})
	var endMS int64
	if err := db.Read.QueryRow(`SELECT window_end_ms FROM digest_buckets WHERE aggregation_key='grace'`).Scan(&endMS); err != nil {
		t.Fatal(err)
	}
	end := time.UnixMilli(endMS)
	store := storage.DigestStore{DB: db}
	claims, err := store.ClaimDue(context.Background(), "early", 1, end.Add(digest.ClaimGrace/2), end.Add(time.Minute))
	if err != nil || len(claims) != 0 {
		t.Fatalf("claim inside grace=%v err=%v", claims, err)
	}
	submit(t, writer, token, []ingest.MessageInput{{Content: "queued before end", RouteKey: "digest", Metadata: map[string]any{"service": "grace"}, ScheduledAt: &created}})
	registry := routing.NewRegistry(storage.RouteStore{DB: db})
	if err := registry.Reload(context.Background()); err != nil {
		t.Fatal(err)
	}
	postWriter := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: end}, ids.NewULIDGenerator(), ingest.QueueCapacity)
	defer postWriter.Close(context.Background())
	late := submitResult(postWriter, token, []ingest.MessageInput{{Content: "at end", RouteKey: "digest", Metadata: map[string]any{"service": "grace"}, ScheduledAt: &created}})
	if !errors.Is(late.Err, ingest.ErrDigestWindowClosed) {
		t.Fatalf("post-boundary error=%v", late.Err)
	}
	claimAt := end.Add(digest.ClaimGrace)
	claims, err = store.ClaimDue(context.Background(), "on-time", 1, claimAt, claimAt.Add(time.Minute))
	if err != nil || len(claims) != 1 {
		t.Fatalf("claim after grace=%v err=%v", claims, err)
	}
	again, err := store.ClaimDue(context.Background(), "duplicate", 1, claimAt, claimAt.Add(time.Minute))
	if err != nil || len(again) != 0 {
		t.Fatalf("duplicate claim=%v err=%v", again, err)
	}
	var total int
	if err := db.Read.QueryRow(`SELECT item_count FROM digest_buckets WHERE aggregation_key='grace'`).Scan(&total); err != nil || total != 2 {
		t.Fatalf("item_count=%d err=%v", total, err)
	}
}

func assertDigestClosedWithoutCountChange(t *testing.T, db *storage.Database, writer *ingest.Writer, token auth.APIToken, input ingest.MessageInput, key string, want int) {
	t.Helper()
	var messagesBefore, messagesAfter, count int
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&messagesBefore)
	result := submitResult(writer, token, []ingest.MessageInput{input})
	if !errors.Is(result.Err, ingest.ErrDigestWindowClosed) {
		t.Fatalf("key %s late error=%v", key, result.Err)
	}
	if err := db.Read.QueryRow(`SELECT item_count FROM digest_buckets WHERE aggregation_key=?`, key).Scan(&count); err != nil || count != want {
		t.Fatalf("key %s count=%d want=%d err=%v", key, count, want, err)
	}
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&messagesAfter)
	if messagesAfter != messagesBefore {
		t.Fatalf("key %s left message before=%d after=%d", key, messagesBefore, messagesAfter)
	}
}

func stage10Writer(t *testing.T, maxOpen int, overflow string, maxItems int) (*storage.Database, *ingest.Writer, auth.APIToken, time.Time) {
	t.Helper()
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 8, 1, 0, 0, 10, 0, time.UTC)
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
