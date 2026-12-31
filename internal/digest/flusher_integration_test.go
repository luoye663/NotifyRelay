package digest_test

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/digest"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/secrets"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func TestFlusherCreatesExactlyOneSystemDeliveryAndQueueSendsIt(t *testing.T) {
	db, store, now := digestFixture(t, 1)
	registry := builtin.MustRegistry()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flusher := digest.NewFlusher(store, templates.NewEngine(time.UTC), registry, clock.Fixed{Time: now}, ids.NewULIDGenerator(), logger)
	claimed, err := flusher.FlushOnce(context.Background())
	if err != nil || claimed != 1 {
		t.Fatalf("FlushOnce()=%d,%v", claimed, err)
	}
	var buckets, messages, deliveries int
	var source, kind, status, content, payload string
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM digest_buckets WHERE status='flushed'),(SELECT count(*) FROM messages WHERE source='system:digest'),(SELECT count(*) FROM deliveries WHERE kind='system'),m.source,d.kind,d.status,m.content,d.rendered_payload_json FROM digest_buckets b JOIN messages m ON m.id=b.output_message_id JOIN deliveries d ON d.message_id=m.id`).Scan(&buckets, &messages, &deliveries, &source, &kind, &status, &content, &payload); err != nil {
		t.Fatal(err)
	}
	if buckets != 1 || messages != 1 || deliveries != 1 || source != "system:digest" || kind != "system" || status != "pending" {
		t.Fatalf("output=%d/%d/%d %s/%s/%s", buckets, messages, deliveries, source, kind, status)
	}
	for _, text := range []string{"Window:", "Total: 2", "Samples: 2", "Omitted: 0", "first", "second"} {
		if !strings.Contains(content, text) || !strings.Contains(payload, text) {
			t.Fatalf("missing %q in content=%q payload=%q", text, content, payload)
		}
	}
	secretManager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	manager := queue.NewManager(storage.QueueStore{DB: db}, registry, secretManager, clock.Fixed{Time: now}, ids.NewULIDGenerator(), logger, func(value time.Duration) time.Duration { return value })
	if err := manager.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = manager.Close(ctx)
	})
	deadline := time.Now().Add(2 * time.Second)
	for {
		if err := db.Read.QueryRow(`SELECT status FROM deliveries WHERE kind='system'`).Scan(&status); err != nil {
			t.Fatal(err)
		}
		if status == "succeeded" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("system delivery status=%s", status)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if _, err := flusher.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE kind='system'`).Scan(&deliveries); err != nil || deliveries != 1 {
		t.Fatalf("duplicate deliveries=%d err=%v", deliveries, err)
	}
}

func TestIdleFlusherDoesNotPoll(t *testing.T) {
	_, baseStore, now := digestFixture(t, 0)
	store := &countingClaimStore{Store: baseStore}
	flusher := digest.NewFlusher(store, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err := flusher.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = flusher.Close(ctx)
	})
	time.Sleep(600 * time.Millisecond)
	store.mu.Lock()
	claims := store.claims
	store.mu.Unlock()
	if claims != 0 {
		t.Fatalf("idle flusher ClaimDue calls = %d, want 0", claims)
	}
}

func TestDigestNextActionUsesWindowAndLease(t *testing.T) {
	db, store, now := digestFixture(t, 1)
	action, ok, err := store.NextAction(context.Background())
	if err != nil || !ok || action.Recover || !action.At.Equal(now.Add(-5*time.Second).Add(digest.ClaimGrace)) {
		t.Fatalf("open NextAction = %+v,%v,%v", action, ok, err)
	}
	lease := now.Add(30 * time.Second)
	if _, err := db.Write.Exec(`UPDATE digest_buckets SET status='processing',lease_until_ms=?`, lease.UnixMilli()); err != nil {
		t.Fatal(err)
	}
	action, ok, err = store.NextAction(context.Background())
	if err != nil || !ok || !action.Recover || !action.At.Equal(lease) {
		t.Fatalf("lease NextAction = %+v,%v,%v", action, ok, err)
	}
}

type countingClaimStore struct {
	digest.Store
	mu     sync.Mutex
	claims int
}

func (s *countingClaimStore) ClaimDue(ctx context.Context, owner string, limit int, now, leaseUntil time.Time) ([]digest.Claim, error) {
	s.mu.Lock()
	s.claims++
	s.mu.Unlock()
	return s.Store.ClaimDue(ctx, owner, limit, now, leaseUntil)
}

func TestClaimLimitRecoveryAndStaleCompletion(t *testing.T) {
	db, store, now := digestFixture(t, 55)
	claims, err := store.ClaimDue(context.Background(), "owner", digest.ClaimLimit, now, now.Add(time.Second))
	if err != nil || len(claims) != digest.ClaimLimit {
		t.Fatalf("claims=%d err=%v", len(claims), err)
	}
	tokens := map[string]bool{}
	for _, claim := range claims {
		if claim.LeaseToken == "" || tokens[claim.LeaseToken] {
			t.Fatalf("invalid lease token %q", claim.LeaseToken)
		}
		tokens[claim.LeaseToken] = true
	}
	recovered, err := store.RecoverExpired(context.Background(), now.Add(2*time.Second), 1000)
	if err != nil || recovered != 50 {
		t.Fatalf("recovered=%d err=%v", recovered, err)
	}
	completed, err := store.Complete(context.Background(), claims[0], digest.Output{MessageID: "stale-message", DeliveryID: "stale-delivery", CreatedAt: now})
	if err != nil || completed {
		t.Fatalf("stale complete=%v,%v", completed, err)
	}
	var count int
	if err := db.Read.QueryRow(`SELECT count(*) FROM messages WHERE id='stale-message'`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("stale output count=%d err=%v", count, err)
	}
}

func TestRenderErrorRetryAndManualClose(t *testing.T) {
	db, store, now := digestFixture(t, 1)
	if _, err := db.Write.Exec(`UPDATE message_templates SET body_template='{{ .Missing }}' WHERE id='target-template'`); err != nil {
		t.Fatal(err)
	}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	flusher := digest.NewFlusher(store, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), logger)
	if _, err := flusher.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var status, lastError string
	if err := db.Read.QueryRow(`SELECT status,last_error FROM digest_buckets`).Scan(&status, &lastError); err != nil || status != "error" || lastError == "" {
		t.Fatalf("render error status=%s error=%q err=%v", status, lastError, err)
	}
	service := digest.NewService(store, clock.Fixed{Time: now})
	actor := digest.Actor{ID: "admin", RequestID: "request", IPAddress: "127.0.0.1"}
	if err := service.Retry(context.Background(), "bucket-000", actor); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`UPDATE message_templates SET body_template='{{ .Content }}' WHERE id='target-template'`); err != nil {
		t.Fatal(err)
	}
	if _, err := flusher.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	if err := db.Read.QueryRow(`SELECT status FROM digest_buckets WHERE id='bucket-000'`).Scan(&status); err != nil || status != "flushed" {
		t.Fatalf("retry status=%s err=%v", status, err)
	}

	if _, err := db.Write.Exec(`UPDATE digest_buckets SET status='open',output_message_id=NULL,window_end_ms=? WHERE id='bucket-000'`, now.Add(time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	if err := service.Close(context.Background(), "bucket-000", actor); err != nil {
		t.Fatal(err)
	}
	claimAt := now.Add(digest.ClaimGrace)
	claims, err := store.ClaimDue(context.Background(), "manual", 1, claimAt, claimAt.Add(time.Minute))
	if err != nil || len(claims) != 1 {
		t.Fatalf("manual close claims=%d err=%v", len(claims), err)
	}
	var audits int
	if err := db.Read.QueryRow(`SELECT count(*) FROM audit_logs WHERE action IN ('digest.error','digest.retry','digest.close','digest.flush')`).Scan(&audits); err != nil || audits < 4 {
		t.Fatalf("digest audits=%d err=%v", audits, err)
	}
}

func TestParentCancellationKeepsClaimsForLeaseRecovery(t *testing.T) {
	db, baseStore, now := digestFixture(t, 4)
	store := &cancelLoadStore{Store: baseStore, entered: make(chan struct{})}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	parent, cancelParent := context.WithCancel(context.Background())
	flusher := digest.NewFlusher(store, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), logger)
	if err := flusher.Start(parent); err != nil {
		t.Fatal(err)
	}
	select {
	case <-store.entered:
	case <-time.After(2 * time.Second):
		t.Fatal("flusher did not reach coordinated LoadClaim")
	}
	cancelParent()
	closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
	defer closeCancel()
	if err := flusher.Close(closeCtx); err != nil {
		t.Fatalf("Close() after parent cancellation: %v", err)
	}
	if flusher.Ready() {
		t.Fatal("flusher remained ready after parent cancellation")
	}
	var processing, errorBuckets, errorAudits int
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM digest_buckets WHERE status='processing'),(SELECT count(*) FROM digest_buckets WHERE status='error'),(SELECT count(*) FROM audit_logs WHERE action='digest.error')`).Scan(&processing, &errorBuckets, &errorAudits); err != nil {
		t.Fatal(err)
	}
	if processing != 4 || errorBuckets != 0 || errorAudits != 0 {
		t.Fatalf("after cancellation processing=%d error=%d error_audits=%d", processing, errorBuckets, errorAudits)
	}

	recoveryTime := now.Add(digest.DefaultLease + time.Millisecond)
	recovered, err := baseStore.RecoverExpired(context.Background(), recoveryTime, 100)
	if err != nil || recovered != 4 {
		t.Fatalf("RecoverExpired()=%d,%v", recovered, err)
	}
	restarted := digest.NewFlusher(baseStore, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: recoveryTime}, ids.NewULIDGenerator(), logger)
	claimed, err := restarted.FlushOnce(context.Background())
	if err != nil || claimed != 4 {
		t.Fatalf("restarted FlushOnce()=%d,%v", claimed, err)
	}
	if _, err := restarted.FlushOnce(context.Background()); err != nil {
		t.Fatal(err)
	}
	var flushed, messages, deliveries int
	if err := db.Read.QueryRow(`SELECT (SELECT count(*) FROM digest_buckets WHERE status='flushed'),(SELECT count(*) FROM messages WHERE source='system:digest'),(SELECT count(*) FROM deliveries WHERE kind='system')`).Scan(&flushed, &messages, &deliveries); err != nil {
		t.Fatal(err)
	}
	if flushed != 4 || messages != 4 || deliveries != 4 {
		t.Fatalf("recovered outputs flushed=%d messages=%d deliveries=%d", flushed, messages, deliveries)
	}
}

type cancelLoadStore struct {
	digest.Store
	entered chan struct{}
	once    sync.Once
}

func (s *cancelLoadStore) LoadClaim(ctx context.Context, _ digest.Claim) (digest.Work, error) {
	s.once.Do(func() { close(s.entered) })
	<-ctx.Done()
	return digest.Work{}, ctx.Err()
}

func digestFixture(t *testing.T, buckets int) (*storage.Database, storage.DigestStore, time.Time) {
	t.Helper()
	db, err := storage.OpenWith(context.Background(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	now := time.Date(2026, 8, 1, 12, 0, 10, 0, time.UTC)
	stamp := now.UnixMilli()
	statements := []string{
		`INSERT INTO channels(id,name,provider_type,enabled,config_json,config_version,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','Fake digest','fake',1,'{"mode":"success","delay_ms":0}',3,100,100,4,15000,3,?,?)`,
		`INSERT INTO message_templates(id,name,provider_type,format,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES('target-template','Fake text','fake','text','{{ .Content }}','{}',4,1,0,?,?)`,
		`INSERT INTO message_templates(id,name,provider_type,format,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES('builtin.digest.summary','Digest Summary','digest','digest','Digest {{ .Key }}
Window: {{ date "2006-01-02 15:04:05 MST" .WindowStart }} - {{ date "2006-01-02 15:04:05 MST" .WindowEnd }}
Total: {{ .TotalCount }}
Samples: {{ .StoredCount }}
Omitted: {{ .DroppedCount }}{{ range .Items }}
- {{ .Title }}: {{ .Content }}{{ end }}','{}',1,1,1,?,?)`,
		`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES('rule','Digest',10,1,1,'{}',?,?)`,
		`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_window_ms,aggregate_max_items,aggregate_overflow,max_attempts_override,created_at_ms,updated_at_ms) VALUES('target','rule','channel','target-template',1,'digest',7,5000,100,'count_only',2,?,?)`,
		`INSERT INTO messages(id,request_id,source,route_key,title,content,content_format,level,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('sample-1','r','test','digest','first','alpha','text','warning','[]','{}','["rule"]','aggregated',?,?,?)`,
		`INSERT INTO messages(id,request_id,source,route_key,title,content,content_format,level,tags_json,metadata_json,matched_rules_json,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('sample-2','r','test','digest','second','beta','text','critical','[]','{}','["rule"]','aggregated',?,?,?)`,
	}
	for index, statement := range statements {
		args := []any{stamp, stamp}
		if index >= 5 {
			args = []any{stamp - 8000, stamp - 8000, stamp - 8000}
		}
		if _, err := db.Write.Exec(statement, args...); err != nil {
			t.Fatalf("seed statement %d: %v", index, err)
		}
	}
	for index := 0; index < buckets; index++ {
		id := "bucket-" + leftPad(index)
		if _, err := db.Write.Exec(`INSERT INTO digest_buckets(id,route_target_id,channel_id,template_id,aggregation_key,window_start_ms,window_end_ms,status,item_count,stored_count,dropped_count,max_items,created_at_ms,updated_at_ms) VALUES(?,'target','channel','target-template',?,?,?,'open',2,2,0,100,?,?)`, id, fmt.Sprintf("api-%d", index), stamp-10000, stamp-5000, stamp-10000, stamp-10000); err != nil {
			t.Fatal(err)
		}
		if index == 0 {
			if _, err := db.Write.Exec(`INSERT INTO digest_bucket_items(bucket_id,message_id,sequence_no,created_at_ms) VALUES(?,?,?,?),(?,?,?,?)`, id, "sample-1", 1, stamp-8000, id, "sample-2", 2, stamp-7000); err != nil {
				t.Fatal(err)
			}
		}
	}
	return db, storage.DigestStore{DB: db}, now
}

func leftPad(value int) string {
	if value < 10 {
		return "00" + string(rune('0'+value))
	}
	return "0" + string(rune('0'+value/10)) + string(rune('0'+value%10))
}
