package ingest_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/ingest"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/templates"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func TestWriterIdempotencyAtomicRollbackDigestAndBatch500(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	seedIngestFixtures(t, db, now)
	routeStore := storage.RouteStore{DB: db}
	registry := routing.NewRegistry(routeStore)
	if err = registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), 64)
	defer writer.Close(ctx)
	committed := make(chan struct {
		channels []string
		digest   bool
	}, 16)
	writer.SetOnCommitted(func(channels []string, digest bool) {
		committed <- struct {
			channels []string
			digest   bool
		}{channels: channels, digest: digest}
	})
	token := auth.APIToken{ID: "token", Scopes: []string{"messages:send", "messages:read:self", "messages:send:direct", "messages:send:routes-and-direct"}, AllowedChannelIDs: []string{"channel"}, RatePerSecond: 10000, Burst: 10000}
	first := submit(t, writer, token, []ingest.MessageInput{{Title: "first", Content: "body", RouteKey: "immediate", IdempotencyKey: "same"}})
	wake := <-committed
	if len(wake.channels) != 1 || wake.channels[0] != "channel" || wake.digest {
		t.Fatalf("immediate commit wake = %#v", wake)
	}
	second := submit(t, writer, token, []ingest.MessageInput{{Title: "first", Content: "body", RouteKey: "immediate", IdempotencyKey: "same"}})
	if first.Messages[0].MessageID != second.Messages[0].MessageID || !second.Messages[0].Deduplicated {
		t.Fatalf("dedup results: %#v %#v", first, second)
	}
	select {
	case wake := <-committed:
		t.Fatalf("deduplicated command emitted wake = %#v", wake)
	default:
	}
	writer.SetOnCommitted(nil)
	direct := submit(t, writer, token, []ingest.MessageInput{{Title: "direct", Content: "body", ChannelIDs: []string{"channel"}}})
	if direct.Messages[0].DeliveryCount != 1 {
		t.Fatalf("direct result = %#v", direct)
	}
	deniedToken := token
	deniedToken.AllowedChannelIDs = nil
	if denied := submitResult(writer, deniedToken, []ingest.MessageInput{{Content: "body", ChannelIDs: []string{"channel"}}}); !errors.Is(denied.Err, ingest.ErrPermission) {
		t.Fatalf("direct permission = %v", denied.Err)
	}
	directIdempotentInput := []ingest.MessageInput{{Title: "direct idempotency", Content: "body", RouteKey: "immediate", ChannelIDs: []string{"channel"}, IdempotencyKey: "direct-options"}}
	directOnly := submitOptions(t, writer, token, directIdempotentInput, ingest.Options{})
	directRetry := submitOptions(t, writer, token, directIdempotentInput, ingest.Options{})
	if directRetry.Messages[0].MessageID != directOnly.Messages[0].MessageID || !directRetry.Messages[0].Deduplicated {
		t.Fatalf("same direct options were not deduplicated: %#v %#v", directOnly, directRetry)
	}
	changedOptions := submitResultOptions(writer, token, directIdempotentInput, ingest.Options{AlsoApplyRoutes: true})
	if !errors.Is(changedOptions.Err, ingest.ErrIdempotencyConflict) {
		t.Fatalf("changed direct options error=%v", changedOptions.Err)
	}
	var directDeliveries, directDigests int
	if err = db.Read.QueryRow(`SELECT (SELECT count(*) FROM deliveries WHERE message_id=?),(SELECT count(*) FROM message_digest_targets WHERE message_id=?)`, directOnly.Messages[0].MessageID, directOnly.Messages[0].MessageID).Scan(&directDeliveries, &directDigests); err != nil || directDeliveries != 1 || directDigests != 0 {
		t.Fatalf("direct option retry changed targets: deliveries=%d digests=%d err=%v", directDeliveries, directDigests, err)
	}
	conflict := submitResult(writer, token, []ingest.MessageInput{{Title: "changed", Content: "body", RouteKey: "immediate", IdempotencyKey: "same"}})
	if !errors.Is(conflict.Err, ingest.ErrIdempotencyConflict) {
		t.Fatalf("conflict = %v", conflict.Err)
	}
	digest := submit(t, writer, token, []ingest.MessageInput{{Title: "digest", Content: "body", RouteKey: "digest", IdempotencyKey: "digest-key"}})
	_ = submit(t, writer, token, []ingest.MessageInput{{Title: "digest", Content: "body", RouteKey: "digest", IdempotencyKey: "digest-key"}})
	var itemCount int
	if err = db.Read.QueryRow(`SELECT item_count FROM digest_buckets`).Scan(&itemCount); err != nil || itemCount != 1 {
		t.Fatalf("digest item_count=%d err=%v result=%#v", itemCount, err, digest)
	}
	if _, err = db.Write.Exec(`UPDATE digest_buckets SET max_items=1 WHERE route_target_id='target-digest'`); err != nil {
		t.Fatal(err)
	}
	dropped := submit(t, writer, token, []ingest.MessageInput{{Title: "digest dropped sample", Content: "body", RouteKey: "digest", IdempotencyKey: "digest-key-2"}})
	status, err := writer.Status(ctx, token.ID, dropped.Messages[0].MessageID)
	if err != nil || status.DigestTargetCount != 1 {
		t.Fatalf("dropped digest status=%#v err=%v", status, err)
	}
	var stored, droppedCount int
	if err = db.Read.QueryRow(`SELECT stored_count,dropped_count FROM digest_buckets`).Scan(&stored, &droppedCount); err != nil || stored != 1 || droppedCount != 1 {
		t.Fatalf("digest counts stored=%d dropped=%d err=%v", stored, droppedCount, err)
	}
	rollback := submitResult(writer, token, []ingest.MessageInput{{Title: "new", Content: "body", RouteKey: "immediate", IdempotencyKey: "new-key"}, {Title: "changed", Content: "body", RouteKey: "immediate", IdempotencyKey: "same"}})
	if !errors.Is(rollback.Err, ingest.ErrIdempotencyConflict) {
		t.Fatalf("rollback error=%v", rollback.Err)
	}
	var count int
	_ = db.Read.QueryRow(`SELECT count(*) FROM messages WHERE idempotency_key='new-key'`).Scan(&count)
	if count != 0 {
		t.Fatalf("atomic rollback left %d messages", count)
	}
	duplicate := ingest.MessageInput{Title: "within batch", Content: "body", RouteKey: "immediate", IdempotencyKey: "within-batch"}
	sameBatch := submit(t, writer, token, []ingest.MessageInput{duplicate, duplicate})
	if len(sameBatch.Messages) != 2 || !sameBatch.Messages[1].Deduplicated || sameBatch.Messages[1].MessageID != sameBatch.Messages[0].MessageID || sameBatch.Messages[1].DeliveryCount != 1 {
		t.Fatalf("deduplicated delivery count=%+v", sameBatch.Messages)
	}
	inputs := make([]ingest.MessageInput, 500)
	for index := range inputs {
		inputs[index] = ingest.MessageInput{Title: fmt.Sprintf("batch-%d", index), Content: "body", RouteKey: "immediate"}
	}
	// 跨分片边界混用有值和 NULL，核对批量写入后键、过期时间和投递仍属于同一行。
	expires := now.Add(time.Hour)
	inputs[127].ExpiresAt = &expires
	inputs[128].IdempotencyKey = "batch-key"
	inputs[199].ExpiresAt = &expires
	inputs[200].IdempotencyKey = "next-key"
	inputs[499].ExpiresAt = &expires
	inputs[499].IdempotencyKey = "last-key"
	batch := submit(t, writer, token, inputs)
	if len(batch.Messages) != 500 {
		t.Fatalf("batch results=%d", len(batch.Messages))
	}
	err = db.Read.QueryRow(`SELECT count(*) FROM messages m JOIN deliveries d ON d.message_id=m.id
 WHERE m.title LIKE 'batch-%' AND coalesce(m.expires_at_ms,0)=CASE WHEN m.title IN ('batch-127','batch-199','batch-499') THEN CAST(? AS BIGINT) ELSE 0 END
 AND d.message_expires_at_ms IS NOT DISTINCT FROM m.expires_at_ms
 AND coalesce(m.idempotency_key,'')=CASE m.title WHEN 'batch-128' THEN 'batch-key' WHEN 'batch-200' THEN 'next-key' WHEN 'batch-499' THEN 'last-key' ELSE '' END
 AND (m.idempotency_hash IS NULL)=(m.idempotency_key IS NULL)`, expires.UnixMilli()).Scan(&count)
	if err != nil || count != 500 {
		t.Fatalf("valid persisted batch rows=%d err=%v", count, err)
	}
}

func TestWriterRendersCustomVariablesFromTemplateSnapshots(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	seedIngestFixtures(t, db, now)
	if _, err = db.Write.Exec(`UPDATE message_templates SET body_template='{{ .Title }}: {{ .Content123 }}',variable_definitions_json='[{"name":"Content123","type":"text","required":true,"has_default":false}]' WHERE id='template'`); err != nil {
		t.Fatal(err)
	}
	registry := routing.NewRegistry(storage.RouteStore{DB: db})
	if err = registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), 64)
	defer writer.Close(ctx)
	token := auth.APIToken{ID: "token", Scopes: []string{"messages:send", "messages:send:direct"}, AllowedChannelIDs: []string{"channel"}, RatePerSecond: 10000, Burst: 10000}
	metadata := map[string]any{"Content123": "哈哈哈哈哈哈哈"}
	routed := submit(t, writer, token, []ingest.MessageInput{{Title: "alert", Content: "body", RouteKey: "immediate", Metadata: metadata}})
	var payload string
	if err = db.Read.QueryRow(`SELECT rendered_payload_json FROM deliveries WHERE message_id=?`, routed.Messages[0].MessageID).Scan(&payload); err != nil || !strings.Contains(payload, "哈哈哈哈哈哈哈") {
		t.Fatalf("routed payload=%q err=%v", payload, err)
	}
	direct := submit(t, writer, token, []ingest.MessageInput{{Title: "direct", Content: "body", ChannelIDs: []string{"channel"}, Metadata: metadata}})
	if err = db.Read.QueryRow(`SELECT rendered_payload_json FROM deliveries WHERE message_id=?`, direct.Messages[0].MessageID).Scan(&payload); err != nil || !strings.Contains(payload, "哈哈哈哈哈哈哈") {
		t.Fatalf("direct payload=%q err=%v", payload, err)
	}
	missing := submitResult(writer, token, []ingest.MessageInput{{Title: "missing", Content: "body", RouteKey: "immediate"}})
	if !errors.Is(missing.Err, ingest.ErrTemplateRender) {
		t.Fatalf("missing variable error=%v", missing.Err)
	}
}

func TestDisabledChannelsAreSkippedAndRetryPolicyIsSnapshotted(t *testing.T) {
	ctx := context.Background()
	db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
	seedIngestFixtures(t, db, now)
	registry := routing.NewRegistry(storage.RouteStore{DB: db})
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	writer := ingest.NewWriter(storage.IngestStore{DB: db}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), 64)
	defer writer.Close(ctx)
	token := auth.APIToken{ID: "token", Scopes: []string{"messages:send", "messages:send:direct"}, AllowedChannelIDs: []string{"channel"}, RatePerSecond: 100, Burst: 100}
	first := submit(t, writer, token, []ingest.MessageInput{{Content: "first", RouteKey: "immediate"}})
	var firstPolicy string
	if err := db.Read.QueryRow(`SELECT retry_policy_id FROM deliveries WHERE message_id=?`, first.Messages[0].MessageID).Scan(&firstPolicy); err != nil {
		t.Fatal(err)
	}
	policy := retrypolicy.Default()
	policy.BackoffSeconds = []int{2, 10}
	if _, err := (storage.ManagementStore{DB: db}).UpdateSettings(ctx, management.Settings{RetryPolicy: policy}, management.Actor{}, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	second := submit(t, writer, token, []ingest.MessageInput{{Content: "second", RouteKey: "immediate"}})
	var secondPolicy string
	if err := db.Read.QueryRow(`SELECT retry_policy_id FROM deliveries WHERE message_id=?`, second.Messages[0].MessageID).Scan(&secondPolicy); err != nil {
		t.Fatal(err)
	}
	if firstPolicy == secondPolicy {
		t.Fatalf("policy was not snapshotted: %s", firstPolicy)
	}
	if _, err := db.Write.Exec(`UPDATE channels SET enabled=0 WHERE id='channel'`); err != nil {
		t.Fatal(err)
	}
	if err := registry.Reload(ctx); err != nil {
		t.Fatal(err)
	}
	routed := submit(t, writer, token, []ingest.MessageInput{{Content: "disabled route", RouteKey: "immediate"}})
	if routed.Messages[0].Status != "no_route" || routed.Messages[0].DeliveryCount != 0 {
		t.Fatalf("disabled route=%+v", routed)
	}
	direct := submitResult(writer, token, []ingest.MessageInput{{Content: "disabled direct", ChannelIDs: []string{"channel"}}})
	if !errors.Is(direct.Err, ingest.ErrChannelDisabled) {
		t.Fatalf("direct error=%v", direct.Err)
	}
	token.RejectIfNoRoute = true
	rejected := submitResult(writer, token, []ingest.MessageInput{{Content: "disabled route", RouteKey: "immediate"}})
	if !errors.Is(rejected.Err, ingest.ErrNoRoute) {
		t.Fatalf("route error=%v", rejected.Err)
	}
}

type delayedIDs chan string

func (g delayedIDs) New() (string, error) { return <-g, nil }

func TestWriterKeepsSubmitOrderWhenPreparationFinishesOutOfOrder(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		store := &blockingStore{started: make(chan struct{}), release: make(chan struct{})}
		close(store.release)
		g := make(delayedIDs)
		writer := ingest.NewWriter(store, routing.NewRegistry(emptyLoader{}), templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, g, 2)
		first, second := make(chan ingest.Result, 1), make(chan ingest.Result, 1)
		if err := writer.Submit(ingest.Command{Atomic: true, Inputs: []ingest.MessageInput{{Content: "slow"}}, ResultCh: first}); err != nil {
			t.Fatal(err)
		}
		// 第一条还在等待生成 ID，第二条已能返回校验错误。即使合批期限
		// 已过，也不能越过前一条先提交或提前回复。
		synctest.Wait()
		if err := writer.Submit(ingest.Command{Atomic: true, Inputs: []ingest.MessageInput{{Content: ""}}, ResultCh: second}); err != nil {
			t.Fatal(err)
		}
		time.Sleep(2 * ingest.BatchWait)
		synctest.Wait()
		if store.persisted() != 0 || len(second) != 0 {
			t.Fatal("later command overtook the first command")
		}
		g <- "first"
		if err := writer.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
		if a, b := <-first, <-second; a.Err != nil || !errors.Is(b.Err, ingest.ErrValidation) || store.persisted() != 2 {
			t.Fatal(a, b)
		}
	})
}

func TestWriterCloseFlushesAndQueueIsBounded(t *testing.T) {
	store := &blockingStore{started: make(chan struct{}), release: make(chan struct{})}
	registry := routing.NewRegistry(emptyLoader{})
	_ = registry.Reload(context.Background())
	writer := ingest.NewWriter(store, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, ids.NewULIDGenerator(), 1)
	token := auth.TokenMetadata{ID: "token"}
	first := ingest.Command{Auth: token, Inputs: []ingest.MessageInput{{Content: "one"}}, Atomic: true, ResultCh: make(chan ingest.Result, 1)}
	if err := writer.Submit(first); err != nil {
		t.Fatal(err)
	}
	<-store.started
	second := ingest.Command{Auth: token, Inputs: []ingest.MessageInput{{Content: "two"}}, Atomic: true, ResultCh: make(chan ingest.Result, 1)}
	if err := writer.Submit(second); err != nil {
		t.Fatal(err)
	}
	third := ingest.Command{Auth: token, Inputs: []ingest.MessageInput{{Content: "three"}}, Atomic: true, ResultCh: make(chan ingest.Result, 1)}
	if err := writer.Submit(third); !errors.Is(err, ingest.ErrOverloaded) {
		t.Fatalf("third Submit()=%v", err)
	}
	close(store.release)
	closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := writer.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
	if store.persisted() != 2 {
		t.Fatalf("persisted=%d", store.persisted())
	}
}

func TestPendingCounterEnforcesAtomicAndConcurrentThreshold(t *testing.T) {
	for _, test := range []struct {
		name          string
		limit         int
		batchAccepted bool
	}{
		{name: "atomic rollback", limit: 499},
		{name: "exact boundary", limit: 501, batchAccepted: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			ctx := context.Background()
			db, err := storage.OpenWith(ctx, t.TempDir(), testdb.Options(t))
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			now := time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)
			seedIngestFixtures(t, db, now)
			registry := routing.NewRegistry(storage.RouteStore{DB: db})
			if err := registry.Reload(ctx); err != nil {
				t.Fatal(err)
			}
			settings := func(context.Context) (management.Settings, error) {
				return management.Settings{MaxPendingDeliveries: test.limit, MaxOpenDigestBuckets: 10000}, nil
			}
			writer := ingest.NewWriter(storage.IngestStore{DB: db, Settings: settings}, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.Fixed{Time: now}, ids.NewULIDGenerator(), ingest.QueueCapacity)
			defer writer.Close(ctx)
			token := auth.APIToken{ID: "token", Scopes: []string{"messages:send"}}
			inputs := make([]ingest.MessageInput, 500)
			for index := range inputs {
				inputs[index] = ingest.MessageInput{Title: fmt.Sprintf("threshold-%d", index), Content: "body", RouteKey: "immediate"}
			}
			batch := submitResult(writer, token, inputs)
			if test.batchAccepted && batch.Err != nil {
				t.Fatal(batch.Err)
			}
			if !test.batchAccepted && !errors.Is(batch.Err, ingest.ErrProtected) {
				t.Fatalf("batch error=%v", batch.Err)
			}
			want := 0
			if test.batchAccepted {
				want = 500
			}
			var counter, messages int
			_ = db.Read.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&counter)
			_ = db.Read.QueryRow(`SELECT count(*) FROM messages`).Scan(&messages)
			if counter != want || messages != want {
				t.Fatalf("counter=%d messages=%d want=%d", counter, messages, want)
			}
			if test.batchAccepted {
				results := make(chan ingest.Result, 2)
				for range 2 {
					go func() {
						results <- submitResult(writer, token, []ingest.MessageInput{{Content: "one", RouteKey: "immediate"}})
					}()
				}
				one, two := <-results, <-results
				if (one.Err == nil) == (two.Err == nil) || (!errors.Is(one.Err, ingest.ErrProtected) && !errors.Is(two.Err, ingest.ErrProtected)) {
					t.Fatalf("concurrent results=%v/%v", one.Err, two.Err)
				}
				_ = db.Read.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&counter)
				if counter != 501 {
					t.Fatalf("counter crossed threshold: %d", counter)
				}
			}
		})
	}
}

func submit(t *testing.T, writer *ingest.Writer, token auth.APIToken, inputs []ingest.MessageInput) ingest.Result {
	t.Helper()
	result := submitResult(writer, token, inputs)
	if result.Err != nil {
		t.Fatalf("submit error=%v", result.Err)
	}
	return result
}
func submitOptions(t *testing.T, writer *ingest.Writer, token auth.APIToken, inputs []ingest.MessageInput, options ingest.Options) ingest.Result {
	t.Helper()
	result := submitResultOptions(writer, token, inputs, options)
	if result.Err != nil {
		t.Fatalf("submit options error=%v", result.Err)
	}
	return result
}
func submitResult(writer *ingest.Writer, token auth.APIToken, inputs []ingest.MessageInput) ingest.Result {
	return submitResultOptions(writer, token, inputs, ingest.Options{})
}
func submitResultOptions(writer *ingest.Writer, token auth.APIToken, inputs []ingest.MessageInput, options ingest.Options) ingest.Result {
	ch := make(chan ingest.Result, 1)
	if err := writer.Submit(ingest.Command{Auth: token.Metadata(), Inputs: inputs, Atomic: true, Options: options, RequestID: "request", ResultCh: ch}); err != nil {
		return ingest.Result{Err: err}
	}
	return <-ch
}
func seedIngestFixtures(t *testing.T, db *storage.Database, now time.Time) {
	t.Helper()
	stamp := now.UnixMilli()
	if _, err := db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,created_at_ms,updated_at_ms) VALUES('token','token','prefix',?,'["messages:send"]',?,?)`, []byte{1}, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	statements := []string{
		`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES('channel','Fake','fake',1,'{"mode":"success","delay_ms":0}',100,100,1,15000,3,?,?)`,
		`INSERT INTO message_templates(id,name,provider_type,format,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES('template','Fake text','fake','text','{{ .Title }}: {{ .Content }}','{}',1,1,0,?,?)`,
		`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES('immediate','Immediate',10,1,1,'{"all":[{"field":"route_key","op":"eq","value":"immediate"}]}',?,?)`,
		`INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES('digest','Digest',20,1,1,'{"all":[{"field":"route_key","op":"eq","value":"digest"}]}',?,?)`,
		`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_max_items,aggregate_overflow,created_at_ms,updated_at_ms) VALUES('target-immediate','immediate','channel','template',1,'immediate',0,100,'count_only',?,?)`,
		`INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_window_ms,aggregate_key_template,aggregate_max_items,aggregate_overflow,created_at_ms,updated_at_ms) VALUES('target-digest','digest','channel','template',1,'digest',0,5000,'{{ .RouteKey }}',100,'count_only',?,?)`}
	for _, statement := range statements {
		if _, err := db.Write.Exec(statement, stamp, stamp); err != nil {
			t.Fatalf("seed: %v", err)
		}
	}
}

type emptyLoader struct{}

func (emptyLoader) LoadEnabled(context.Context) ([]routing.Rule, error) { return nil, nil }

type blockingStore struct {
	started, release chan struct{}
	once             sync.Once
	mu               sync.Mutex
	count            int
}

func (b *blockingStore) DirectShortIDs(context.Context, []string) (map[string]string, error) {
	return nil, nil
}
func (b *blockingStore) DirectTargets(context.Context, []string) ([]routing.Target, error) {
	return nil, nil
}
func (b *blockingStore) Persist(_ context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	b.once.Do(func() { close(b.started) })
	<-b.release
	b.mu.Lock()
	b.count += len(commands)
	b.mu.Unlock()
	results := make([]ingest.Result, len(commands))
	for index, command := range commands {
		if command.Err != nil {
			results[index].Err = command.Err
		} else {
			results[index].Messages = []ingest.MessageResult{{MessageID: "ok"}}
		}
	}
	return results
}
func (b *blockingStore) Status(context.Context, string, string) (ingest.MessageStatus, error) {
	return ingest.MessageStatus{}, nil
}
func (b *blockingStore) persisted() int { b.mu.Lock(); defer b.mu.Unlock(); return b.count }

func batchCommand(t *testing.T, id, key, content string) ingest.PreparedCommand {
	t.Helper()
	input, err := ingest.Normalize(ingest.MessageInput{Content: content, IdempotencyKey: key}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	target := routing.Target{ChannelID: "channel", TemplateID: "template", Channel: routing.ChannelSnapshot{Name: "Fake", ProviderType: "fake", ConfigVersion: 1}, Template: routing.TemplateSnapshot{Version: 1}}
	return ingest.PreparedCommand{Auth: auth.TokenMetadata{ID: "token"}, Messages: []ingest.PreparedMessage{{
		ID: id, RequestID: id, Input: input, Deliveries: []ingest.Delivery{{ID: "d-" + id, Target: target, PayloadJSON: "{}", PayloadHash: "hash", MaxAttempts: 3}},
	}}}
}

func TestIngestGroupRollbackIsolatesKeysAndCounts(t *testing.T) {
	db, err := storage.OpenWith(t.Context(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedIngestFixtures(t, db, time.Now())
	store := storage.IngestStore{DB: db}
	first := batchCommand(t, "first", "a", "one")
	broken := batchCommand(t, "broken", "b", "two")
	broken.Messages[0].Deliveries[0].Target.TemplateID = "missing"
	next := batchCommand(t, "next", "b", "two")
	retry := batchCommand(t, "retry", "a", "one")
	conflict := batchCommand(t, "conflict", "c", "three")
	conflict.Messages = append(conflict.Messages, batchCommand(t, "unused", "a", "changed").Messages[0])
	last := batchCommand(t, "last", "c", "three")
	got := store.Persist(t.Context(), []ingest.PreparedCommand{first, broken, next, retry, conflict, last})
	if got[1].Err == nil || !errors.Is(got[4].Err, ingest.ErrIdempotencyConflict) {
		t.Fatalf("failed commands: %+v", got)
	}
	for i, want := range map[int]string{0: "first", 2: "next", 3: "first", 5: "last"} {
		if got[i].Err != nil || len(got[i].Messages) != 1 || got[i].Messages[0].MessageID != want || got[i].Messages[0].Deduplicated != (i == 3) {
			t.Fatalf("result %d: %+v", i, got)
		}
	}
	var messages, pending int
	if err = db.Read.QueryRow("SELECT (SELECT count(*) FROM messages),pending_retry_count FROM delivery_queue_counters WHERE id=1").Scan(&messages, &pending); err != nil || messages != 3 || pending != 3 {
		t.Fatal(messages, pending, err)
	}
}

func TestPostgresLostIngestCommitRequiresExplicitRetry(t *testing.T) {
	opts := testdb.Options(t)
	if opts.Driver != config.Postgres {
		t.Skip("requires PostgreSQL")
	}
	wire := testdb.DelayPostgres(t, &opts, 0)
	db, err := storage.OpenWith(t.Context(), t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	seedIngestFixtures(t, db, time.Now())
	store := storage.IngestStore{DB: db}
	wire.DropCommit()
	first := store.Persist(t.Context(), []ingest.PreparedCommand{batchCommand(t, "first", "a", "one")})[0]
	if first.Err == nil || len(first.Messages) != 0 {
		t.Fatalf("unknown commit reported success: %+v", first)
	}
	retry := store.Persist(t.Context(), []ingest.PreparedCommand{batchCommand(t, "retry", "a", "one")})[0]
	if retry.Err != nil || !retry.Messages[0].Deduplicated || retry.Messages[0].MessageID != "first" {
		t.Fatalf("explicit retry: %+v", retry)
	}
}
