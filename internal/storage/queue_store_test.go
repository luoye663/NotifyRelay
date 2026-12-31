package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

func TestDeliveryListCursorUsesImmutableCreatedAt(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "d4", "normal", true, 3, now)
	for _, id := range []string{"d3", "d2", "d1"} {
		seedAdditionalDelivery(t, db, "channel", id, "normal", 3, now, nil)
	}
	store := QueueStore{DB: db}
	// 同毫秒的不同状态要按 ID 归并。页间的终态记录和其他通道不能改变游标边界。
	seedQueueDelivery(t, db, "other", "d25", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "channel", "d26", "normal", 3, now, nil)
	if _, err := db.Write.Exec(`UPDATE deliveries SET status=CASE id
	    WHEN 'd3' THEN 'retry' WHEN 'd2' THEN 'processing' WHEN 'd26' THEN 'succeeded' ELSE status END`); err != nil {
		t.Fatal(err)
	}
	options := queue.ListOptions{Channel: "channel", Status: "backlog", Limit: 2}
	first, err := store.List(t.Context(), options)
	if err != nil || len(first.Items) != 2 || first.Items[0].ID != "d4" || first.Items[1].ID != "d3" || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	if _, err := db.Write.Exec(`UPDATE deliveries SET updated_at_ms=? WHERE id='d3'`, now.Add(24*time.Hour).UnixMilli()); err != nil {
		t.Fatal(err)
	}
	cursor, err := management.DecodeCursor(first.NextCursor)
	if err != nil {
		t.Fatal(err)
	}
	options.Cursor = cursor
	second, err := store.List(t.Context(), options)
	if err != nil || len(second.Items) != 2 || second.Items[0].ID != "d2" || second.Items[1].ID != "d1" {
		t.Fatalf("second page after update = %+v, %v", second, err)
	}
	seen := map[string]bool{}
	for _, item := range append(first.Items, second.Items...) {
		if seen[item.ID] {
			t.Fatalf("duplicate delivery %s", item.ID)
		}
		seen[item.ID] = true
	}
	if len(seen) != 4 {
		t.Fatalf("seen = %#v", seen)
	}
	filtered, err := store.List(context.Background(), queue.ListOptions{Limit: 10, FromMS: now.UnixMilli(), ToMS: now.UnixMilli()})
	if err != nil || len(filtered.Items) != 6 {
		t.Fatalf("created_at filter = %+v, %v", filtered, err)
	}
	byMessage, err := store.List(context.Background(), queue.ListOptions{Limit: 10, MessageID: "message-d2"})
	if err != nil || len(byMessage.Items) != 1 || byMessage.Items[0].ID != "d2" {
		t.Fatalf("message_id filter = %+v, %v", byMessage, err)
	}
	service := queue.NewService(store, clock.Fixed{Time: now}, nil)
	for _, options := range []queue.ListOptions{{Status: "unknown"}, {Provider: "Fake!"}, {Channel: string(make([]byte, 129))}, {MessageID: string(make([]byte, 129))}, {FromMS: 2, ToMS: 1}} {
		if _, err := service.List(context.Background(), options); !errors.Is(err, queue.ErrInvalid) {
			t.Fatalf("List(%+v) error = %v", options, err)
		}
	}
}

func TestQueueScheduleQueriesCoverFutureExpiryBlockAndLease(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "future", "normal", true, 3, now)
	future := now.Add(10 * time.Minute)
	if _, err := db.Write.Exec(`UPDATE deliveries SET available_at_ms=? WHERE id='future'`, millis(future)); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	next, ok, err := store.NextWake(context.Background(), "channel", now)
	if err != nil || !ok || !next.Equal(future) {
		t.Fatalf("future NextWake = %v,%v,%v", next, ok, err)
	}
	ids, err := store.DiscoverDue(context.Background(), now)
	if err != nil || len(ids) != 0 {
		t.Fatalf("early DiscoverDue = %v,%v", ids, err)
	}
	expires := now.Add(time.Minute)
	if _, err := db.Write.Exec(`UPDATE messages SET expires_at_ms=? WHERE id='message-future'`, millis(expires)); err != nil {
		t.Fatal(err)
	}
	next, ok, err = store.NextPendingExpiry(t.Context())
	if err != nil || !ok || !next.Equal(expires) {
		t.Fatalf("next pending expiry = %v,%v,%v", next, ok, err)
	}
	if _, ok, err := store.NextWake(t.Context(), "channel", expires); err != nil || ok {
		t.Fatalf("expired task woke the sender: %v %v", ok, err)
	}
	ids, err = store.DiscoverDue(context.Background(), expires)
	if err != nil || len(ids) != 0 {
		t.Fatalf("expired DiscoverDue = %v,%v", ids, err)
	}

	if _, err := db.Write.Exec(`UPDATE messages SET expires_at_ms=NULL WHERE id='message-future'`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='processing',lease_until_ms=? WHERE id='future'`, millis(now.Add(30*time.Second))); err != nil {
		t.Fatal(err)
	}
	lease, ok, err := store.NextLeaseExpiry(context.Background())
	if err != nil || !ok || !lease.Equal(now.Add(30*time.Second)) {
		t.Fatalf("NextLeaseExpiry = %v,%v,%v", lease, ok, err)
	}
}

func TestQueueScheduleDiscoveryWithSparseAndBackloggedChannels(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "hot", "ready", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "hot", "duplicate", "normal", 3, now, nil)
	seedQueueDelivery(t, db, "muted", "disabled", "normal", false, 3, now)
	seedQueueDelivery(t, db, "probe", "test", "test", false, 3, now)
	seedQueueDelivery(t, db, "blocked", "blocked", "normal", true, 3, now)
	seedQueueDelivery(t, db, "again", "retry", "normal", true, 3, now)
	if _, err := db.Write.Exec(`UPDATE channels SET blocked_until_ms=? WHERE id='blocked'`, millis(now)+1); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='retry' WHERE id='retry'`); err != nil {
		t.Fatal(err)
	}
	s := QueueStore{DB: db}
	check := func() {
		t.Helper()
		ids, err := s.DiscoverDue(t.Context(), now)
		slices.Sort(ids)
		if err != nil || !slices.Equal(ids, []string{"again", "hot", "probe"}) {
			t.Fatalf("due channels=%v err=%v", ids, err)
		}
	}
	check()
	// 一条通道的积压超过一页后，其他通道仍须被唤醒，停用通道仅允许测试投递。
	if _, err := db.Write.Exec(`WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<129)
	    INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms)
	    SELECT 'more-'||n,'message-ready','hot','hot','fake',1,'pending','{}','hash',3,1,1,1 FROM seq`); err != nil {
		t.Fatal(err)
	}
	check()
}

func TestClaimDueIsExclusiveAcrossOneHundredWorkersAndStaleCompletionIsIgnored(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "delivery", "normal", true, 8, now)
	store := QueueStore{DB: db}
	var claimed atomic.Int32
	var winner queue.ClaimedDelivery
	var winnerMu sync.Mutex
	var wg sync.WaitGroup
	for i := 0; i < 100; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			items, err := store.ClaimDue(context.Background(), "channel", "owner", 1, now, now.Add(time.Minute))
			if err != nil {
				t.Errorf("ClaimDue: %v", err)
				return
			}
			if len(items) == 1 {
				claimed.Add(1)
				winnerMu.Lock()
				winner = items[0]
				winnerMu.Unlock()
			}
		}()
	}
	wg.Wait()
	if claimed.Load() != 1 {
		t.Fatalf("claims = %d, want 1", claimed.Load())
	}
	updated, err := store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: "stale", Outcome: "success", FinishedAt: now, PersistHealth: true})
	if err != nil || updated {
		t.Fatalf("stale Complete = %v, %v", updated, err)
	}
	updated, err = store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: winner.LeaseToken, Outcome: "success", FinishedAt: now.Add(time.Second), PersistHealth: true})
	if err != nil || !updated {
		t.Fatalf("winner Complete = %v, %v", updated, err)
	}
	item, err := store.Get(context.Background(), "delivery")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "succeeded" || len(item.Attempts) != 1 || item.Attempts[0].Outcome != "success" {
		t.Fatalf("delivery = %+v", item)
	}
}

func TestRecoverExpiredMarksAttemptAbandonedAndEventuallyDead(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "delivery", "normal", true, 2, now)
	store := QueueStore{DB: db}
	claimed, err := store.ClaimDue(context.Background(), "channel", "owner", 1, now, now.Add(time.Minute))
	if err != nil || len(claimed) != 1 {
		t.Fatalf("claim: %v %+v", err, claimed)
	}
	count, err := store.RecoverExpired(context.Background(), now.Add(2*time.Minute), 10, func(int, retrypolicy.Policy) time.Duration { return time.Second })
	if err != nil || count != 1 {
		t.Fatalf("recover = %d, %v", count, err)
	}
	item, err := store.Get(context.Background(), "delivery")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "retry" || item.LastErrorCode != "LEASE_EXPIRED" || item.Attempts[0].Outcome != "abandoned" {
		t.Fatalf("after recovery = %+v", item)
	}
	claimed, err = store.ClaimDue(context.Background(), "channel", "owner", 1, now.Add(3*time.Minute), now.Add(4*time.Minute))
	if err != nil || len(claimed) != 1 {
		t.Fatalf("reclaim: %v %+v", err, claimed)
	}
	count, err = store.RecoverExpired(context.Background(), now.Add(5*time.Minute), 10, func(int, retrypolicy.Policy) time.Duration { return time.Second })
	if err != nil || count != 1 {
		t.Fatalf("second recover = %d, %v", count, err)
	}
	item, err = store.Get(context.Background(), "delivery")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "dead" || len(item.Attempts) != 2 {
		t.Fatalf("dead delivery = %+v", item)
	}
}

func TestDisabledChannelClaimsOnlyTestAndExpiredDeliveryIsCancelled(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "normal", "normal", false, 3, now)
	seedAdditionalDelivery(t, db, "channel", "test", "test", 3, now, nil)
	expired := now.Add(-time.Second)
	seedAdditionalDelivery(t, db, "channel", "expired", "normal", 3, now, &expired)
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(context.Background(), "channel", "owner", 10, now, now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 1 || items[0].ID != "test" {
		t.Fatalf("claimed %+v", items)
	}
	item, err := store.Get(context.Background(), "normal")
	if err != nil || item.Status != "pending" {
		t.Fatalf("normal = %+v %v", item, err)
	}
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 1 {
		t.Fatalf("expire: %d %v", n, err)
	}
	item, err = store.Get(context.Background(), "expired")
	if err != nil || item.Status != "cancelled" {
		t.Fatalf("expired = %+v %v", item, err)
	}
}

func TestRetryCancelReplayAndMessageReconciliationPreserveHistory(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "delivery", "normal", true, 3, now)
	expires := now.Add(10 * time.Second)
	if _, err := db.Write.Exec(`UPDATE messages SET expires_at_ms=? WHERE id='message-delivery'`, millis(expires)); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(context.Background(), "channel", "owner", 1, now, now.Add(time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("claim: %v %+v", err, items)
	}
	updated, err := store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: items[0].LeaseToken, Outcome: "retry", Retryable: true, AvailableAt: now.Add(time.Hour), RetryAfter: now.Add(time.Hour), FinishedAt: now.Add(time.Second), HealthStatus: "degraded", ConsecutiveFailures: 1})
	if err != nil || !updated {
		t.Fatalf("retry completion: %v %v", updated, err)
	}
	actor := queue.Actor{ID: "admin", RequestID: "request"}
	if err := store.RetryNow(context.Background(), "delivery", actor, now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	items, err = store.ClaimDue(context.Background(), "channel", "owner", 1, now.Add(3*time.Second), now.Add(time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("retry claim: %v %+v", err, items)
	}
	updated, err = store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: items[0].LeaseToken, Outcome: "permanent_failure", FinishedAt: now.Add(4 * time.Second), HealthStatus: "degraded", ConsecutiveFailures: 2,
		ErrorMessage: strings.Repeat("错", 334), ResponseExcerpt: "503\x00" + strings.Repeat("警", 700)})
	if err != nil || !updated {
		t.Fatalf("dead completion: %v %v", updated, err)
	}
	var messageStatus string
	if err := db.Read.QueryRow(`SELECT status FROM messages WHERE id='message-delivery'`).Scan(&messageStatus); err != nil {
		t.Fatal(err)
	}
	if messageStatus != "failed" {
		t.Fatalf("message status=%q", messageStatus)
	}
	newID, err := store.Replay(context.Background(), "delivery", actor, now.Add(5*time.Second), "replay")
	if err != nil || newID != "replay" {
		t.Fatalf("replay=%q %v", newID, err)
	}
	items, err = store.ClaimDue(context.Background(), "channel", "owner", 1, now.Add(6*time.Second), now.Add(time.Minute))
	if err != nil || len(items) != 1 || items[0].ID != "replay" {
		t.Fatalf("replay claim: %v %+v", err, items)
	}
	updated, err = store.Complete(context.Background(), queue.Completion{DeliveryID: "replay", ChannelID: "channel", LeaseToken: items[0].LeaseToken, Outcome: "success", FinishedAt: now.Add(7 * time.Second), PersistHealth: true})
	if err != nil || !updated {
		t.Fatalf("replay complete: %v %v", updated, err)
	}
	original, err := store.Get(context.Background(), "delivery")
	if err != nil {
		t.Fatal(err)
	}
	replay, err := store.Get(context.Background(), "replay")
	if err != nil {
		t.Fatal(err)
	}
	if original.LastErrorMessage != strings.Repeat("错", 333) {
		t.Fatalf("truncated provider error = %q", original.LastErrorMessage)
	}
	if original.Status != "dead" || replay.Status != "succeeded" || replay.ReplayOfDeliveryID != "delivery" {
		t.Fatalf("history: original=%+v replay=%+v", original, replay)
	}
	if err := db.Read.QueryRow(`SELECT status FROM messages WHERE id='message-delivery'`).Scan(&messageStatus); err != nil {
		t.Fatal(err)
	}
	if messageStatus != "partial" {
		t.Fatalf("replayed message status=%q", messageStatus)
	}
	// 重放让终态消息重新参与过期调度。到达有效期边界时，新增任务必须被清理。
	if _, err := store.Replay(t.Context(), "delivery", actor, now.Add(8*time.Second), "late-replay"); err != nil {
		t.Fatal(err)
	}
	// 预留名额时仍有效，等到事务真正领取时已经到期。
	store.Clock = clock.Fixed{Time: expires}
	items, err = store.ClaimDue(t.Context(), "channel", "owner", 1, now.Add(9*time.Second), now.Add(time.Minute))
	if err != nil || len(items) != 0 {
		t.Fatalf("expired replay claim: %v %+v", err, items)
	}
	if n, err := store.ExpirePendingBatch(t.Context(), expires); err != nil || n != 1 {
		t.Fatalf("expire replay: %d %v", n, err)
	}
	assertDeliveryStatus(t, db.Read, "late-replay", "cancelled")
	assertPendingCounter(t, db, 0)
}

func TestRecoverExpiredCancelsMessageThatExpiredWhileProcessing(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	expires := now.Add(30 * time.Second)
	seedQueueDelivery(t, db, "channel", "delivery", "normal", true, 3, now)
	_, err := db.Write.Exec(`UPDATE messages SET expires_at_ms=? WHERE id='message-delivery'`, expires.UnixMilli())
	if err != nil {
		t.Fatal(err)
	}
	// 同批中分别有消息到期、重试耗尽、可重试和租约仍有效的任务。
	seedAdditionalDelivery(t, db, "channel", "spent", "normal", 1, now, nil)
	seedAdditionalDelivery(t, db, "channel", "again", "normal", 3, now, nil)
	seedAdditionalDelivery(t, db, "channel", "active", "normal", 3, now, nil)
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(context.Background(), "channel", "owner", 4, now, now.Add(time.Minute))
	if err != nil || len(items) != 4 {
		t.Fatalf("claim: %v %+v", err, items)
	}
	if _, err = db.Write.Exec(`UPDATE deliveries SET lease_until_ms=? WHERE id='active'`, millis(now.Add(3*time.Minute))); err != nil {
		t.Fatal(err)
	}
	count, err := store.RecoverExpired(context.Background(), now.Add(2*time.Minute), 10, func(int, retrypolicy.Policy) time.Duration { return time.Second })
	if err != nil || count != 3 {
		t.Fatalf("recover: %d %v", count, err)
	}
	item, err := store.Get(context.Background(), "delivery")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "cancelled" || item.LastErrorCode != "MESSAGE_EXPIRED" || item.Attempts[0].Outcome != "abandoned" {
		t.Fatalf("delivery=%+v", item)
	}
	assertDeliveryStatus(t, db.Read, "spent", "dead")
	assertDeliveryStatus(t, db.Read, "again", "retry")
	assertDeliveryStatus(t, db.Read, "active", "processing")
	assertPendingCounter(t, db, 1)
	var abandoned, running int
	err = db.Read.QueryRow(`SELECT count(*) FILTER(WHERE outcome='abandoned'), count(*) FILTER(WHERE delivery_id='active' AND outcome='running') FROM delivery_attempts`).Scan(&abandoned, &running)
	if err != nil || abandoned != 3 || running != 1 {
		t.Fatalf("attempts abandoned=%d running=%d err=%v", abandoned, running, err)
	}
}

func TestPendingCounterTracksQueueLifecycleDeleteAndRollback(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "delivery", "normal", true, 3, now)
	assertPendingCounter(t, db, 1)
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(context.Background(), "channel", "owner", 1, now, now.Add(time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("claim: %v %+v", err, items)
	}
	assertPendingCounter(t, db, 0)
	updated, err := store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: items[0].LeaseToken, Outcome: "retry", AvailableAt: now.Add(time.Second), FinishedAt: now, Retryable: true, HealthStatus: "degraded", ConsecutiveFailures: 1})
	if err != nil || !updated {
		t.Fatalf("retry complete: %v %v", updated, err)
	}
	assertPendingCounter(t, db, 1)
	if err := store.RetryNow(context.Background(), "delivery", queue.Actor{ID: "admin"}, now); err != nil {
		t.Fatal(err)
	}
	assertPendingCounter(t, db, 1)
	items, err = store.ClaimDue(context.Background(), "channel", "owner", 1, now.Add(time.Second), now.Add(time.Minute))
	if err != nil || len(items) != 1 {
		t.Fatalf("second claim: %v %+v", err, items)
	}
	assertPendingCounter(t, db, 0)
	updated, err = store.Complete(context.Background(), queue.Completion{DeliveryID: "delivery", ChannelID: "channel", LeaseToken: items[0].LeaseToken, Outcome: "permanent_failure", FinishedAt: now.Add(2 * time.Second), HealthStatus: "degraded", ConsecutiveFailures: 2})
	if err != nil || !updated {
		t.Fatalf("dead complete: %v %v", updated, err)
	}
	if _, err := store.Replay(context.Background(), "delivery", queue.Actor{ID: "admin"}, now.Add(3*time.Second), "replay"); err != nil {
		t.Fatal(err)
	}
	assertPendingCounter(t, db, 1)
	if err := store.Cancel(context.Background(), "replay", queue.Actor{ID: "admin"}, now.Add(4*time.Second)); err != nil {
		t.Fatal(err)
	}
	assertPendingCounter(t, db, 0)
	seedAdditionalDelivery(t, db, "channel", "delete", "normal", 3, now, nil)
	assertPendingCounter(t, db, 1)
	if _, err := db.Write.Exec(`DELETE FROM messages WHERE id='message-delete'`); err != nil {
		t.Fatal(err)
	}
	assertPendingCounter(t, db, 0)
	tx, err := db.Write.Begin()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO messages(id,request_id,content,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('rollback-message','request','body',?,?,?)`, millis(now), millis(now), millis(now)); err != nil {
		t.Fatal(err)
	}
	if _, err := tx.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES('rollback','rollback-message','channel','normal','channel','fake',1,'pending','{}','hash',3,?,?,?)`, millis(now), millis(now), millis(now)); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	assertPendingCounter(t, db, 0)
}

func assertPendingCounter(t *testing.T, db *Database, want int) {
	t.Helper()
	var counter, actual int
	if err := db.Read.QueryRow(`SELECT pending_retry_count FROM delivery_queue_counters WHERE id=1`).Scan(&counter); err != nil {
		t.Fatal(err)
	}
	if err := db.Read.QueryRow(`SELECT count(*) FROM deliveries WHERE status IN ('pending','retry')`).Scan(&actual); err != nil {
		t.Fatal(err)
	}
	if counter != want || actual != want {
		t.Fatalf("pending counter=%d actual=%d want=%d", counter, actual, want)
	}
}

func TestDeadLetterCancelBatchRejectsNonDeadAndRollsBackEverything(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "dead", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "channel", "pending", "normal", 3, now, nil)
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='dead',completed_at_ms=? WHERE id='dead'`, millis(now)); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	actor := queue.Actor{ID: "admin", RequestID: "request"}
	newIDCalls := 0
	_, err := store.Batch(context.Background(), []string{"dead", "pending"}, false, actor, now, func() (string, error) {
		newIDCalls++
		return "unused", nil
	})
	if !errors.Is(err, queue.ErrConflict) {
		t.Fatalf("mixed dead batch error = %v, want conflict", err)
	}
	assertDeliveryStatus(t, db.Read, "dead", "dead")
	assertDeliveryStatus(t, db.Read, "pending", "pending")
	if newIDCalls != 0 {
		t.Fatalf("ID generator called %d times for cancel batch", newIDCalls)
	}
	var audits int
	if err := db.Read.QueryRow(`SELECT count(*) FROM audit_logs WHERE action IN ('delivery.cancel','dead_letter.cancel_batch')`).Scan(&audits); err != nil {
		t.Fatal(err)
	}
	if audits != 0 {
		t.Fatalf("rolled back batch audits = %d, want 0", audits)
	}

	_, err = store.Batch(context.Background(), []string{"dead", "missing"}, false, actor, now, func() (string, error) { return "unused", nil })
	if !errors.Is(err, queue.ErrNotFound) {
		t.Fatalf("missing dead batch error = %v, want not found", err)
	}
	assertDeliveryStatus(t, db.Read, "dead", "dead")

	// 两个输入只能更新一行时，必须撤销已执行的取消、汇总和审计。
	_, err = store.Batch(t.Context(), []string{"dead", "dead"}, false, actor, now, nil)
	if !errors.Is(err, queue.ErrConflict) {
		t.Fatalf("duplicate cancellation: %v", err)
	}
	assertDeliveryStatus(t, db.Read, "dead", "dead")
	if _, err = store.Batch(t.Context(), []string{"dead"}, false, actor, now, nil); err != nil {
		t.Fatal(err)
	}
	assertDeliveryStatus(t, db.Read, "dead", "cancelled")
	if err := db.Read.QueryRow(`SELECT count(*) FROM audit_logs WHERE request_id='request'`).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("cancel audits = %d, error %v", audits, err)
	}
}

func TestDeadLetterReplayBatchCommitsInInputOrderAndWakesOnce(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "a", "first", "normal", true, 3, now)
	seedQueueDelivery(t, db, "b", "last", "normal", true, 3, now)
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='dead',completed_at_ms=?`, millis(now)); err != nil {
		t.Fatal(err)
	}
	svc := queue.NewService(QueueStore{DB: db}, clock.Fixed{Time: now}, ids.NewULIDGenerator())
	actor := queue.Actor{ID: "admin", RequestID: "replay-batch"}
	var woken []string
	svc.SetOnChange(func(channels ...string) { woken = append(woken, channels...) })
	original := []string{"last", "first", "last"}
	// 已归档通道无法插入新任务。即使其他行满足条件，也不能留下部分重放或提前通知。
	if _, err := db.Write.Exec(`UPDATE channels SET enabled=0,archived_at_ms=? WHERE id='a'`, millis(now)); err != nil {
		t.Fatal(err)
	}
	if created, err := svc.Batch(t.Context(), original, true, actor); !errors.Is(err, queue.ErrConflict) || len(created) != 0 || len(woken) != 0 {
		t.Fatalf("partial replay created=%v wakes=%v error=%v", created, woken, err)
	}
	assertPendingCounter(t, db, 0)
	if _, err := db.Write.Exec(`UPDATE channels SET enabled=1,archived_at_ms=NULL WHERE id='a'`); err != nil {
		t.Fatal(err)
	}
	created, err := svc.Batch(t.Context(), original, true, actor)
	if err != nil || len(created) != len(original) || created[0] == created[2] || !slices.Equal(woken, []string{"a", "b"}) {
		t.Fatalf("replay created=%v wakes=%v error=%v", created, woken, err)
	}
	assertPendingCounter(t, db, len(original))
	for i, id := range created {
		var source, status string
		detail, _ := json.Marshal(map[string]string{"new_delivery_id": id})
		err := db.Read.QueryRow(`SELECT d.replay_of_delivery_id,m.status FROM deliveries d
		JOIN messages m ON m.id=d.message_id JOIN audit_logs a ON a.resource_id=d.replay_of_delivery_id
		WHERE d.id=? AND d.status='pending' AND a.action='delivery.replay' AND a.summary_json=?`, id, string(detail)).Scan(&source, &status)
		if err != nil || source != original[i] || status != "routed" {
			t.Fatalf("replay %d source=%s status=%s error=%v", i, source, status, err)
		}
	}
	var summary string
	var audits int
	err = db.Read.QueryRow(`SELECT summary_json,(SELECT count(*) FROM audit_logs WHERE request_id='replay-batch')
	FROM audit_logs WHERE action='dead_letter.replay_batch'`).Scan(&summary, &audits)
	var logged map[string][]string
	if err != nil || audits != len(original)+1 || json.Unmarshal([]byte(summary), &logged) != nil || !slices.Equal(logged["delivery_ids"], original) || !slices.Equal(logged["created_ids"], created) {
		t.Fatalf("audits=%d summary=%s error=%v", audits, summary, err)
	}
}

func TestSucceededDeliveryClearsErrorFieldsAndKeepsAttemptProviderCode(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "d-ok", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "channel", "d-legacy", "normal", 3, now, nil)
	store := QueueStore{DB: db}

	// Simulate a previous retry failure followed by a successful attempt.
	if _, err := db.Write.Exec(`UPDATE deliveries SET last_error_code='SERVER_ERROR',last_error_message='upstream 503' WHERE id='d-ok'`); err != nil {
		t.Fatal(err)
	}
	claimed, err := store.ClaimDue(context.Background(), "channel", "owner", 1, now, now.Add(time.Minute))
	if err != nil || len(claimed) != 1 || claimed[0].ID != "d-ok" {
		t.Fatalf("ClaimDue = %+v, %v", claimed, err)
	}
	updated, err := store.Complete(context.Background(), queue.Completion{
		DeliveryID: "d-ok",
		ChannelID:  "channel",
		LeaseToken: claimed[0].LeaseToken,
		Outcome:    "success",
		HTTPStatus: 200,
		ErrorCode:  "OK",
		FinishedAt: now.Add(time.Second),
	})
	if err != nil || !updated {
		t.Fatalf("Complete = %v, %v", updated, err)
	}

	var storedCode, storedMsg sql.NullString
	if err := db.Read.QueryRow(`SELECT last_error_code,last_error_message FROM deliveries WHERE id='d-ok'`).Scan(&storedCode, &storedMsg); err != nil {
		t.Fatal(err)
	}
	if storedCode.Valid || storedMsg.Valid {
		t.Fatalf("stored delivery error = (%v,%v), want (NULL,NULL)", storedCode, storedMsg)
	}

	item, err := store.Get(context.Background(), "d-ok")
	if err != nil {
		t.Fatal(err)
	}
	if item.Status != "succeeded" || item.LastErrorCode != "" || item.LastErrorMessage != "" {
		t.Fatalf("succeeded delivery = %+v, want cleared error fields", item)
	}
	if len(item.Attempts) != 1 || item.Attempts[0].ProviderCode != "OK" {
		t.Fatalf("attempts = %+v, want provider_code OK", item.Attempts)
	}

	// Verify legacy succeeded rows with persisted last_error_code='OK' are normalized on read.
	if _, err := db.Write.Exec(`UPDATE deliveries SET status='succeeded',last_error_code='OK',last_error_message='' WHERE id='d-legacy'`); err != nil {
		t.Fatal(err)
	}
	legacy, err := store.Get(context.Background(), "d-legacy")
	if err != nil {
		t.Fatal(err)
	}
	if legacy.LastErrorCode != "" || legacy.LastErrorMessage != "" {
		t.Fatalf("legacy succeeded delivery = %+v, want empty error fields", legacy)
	}
}

func assertDeliveryStatus(t *testing.T, db *sql.DB, id, want string) {
	t.Helper()
	var got string
	if err := db.QueryRow(`SELECT status FROM deliveries WHERE id=?`, id).Scan(&got); err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Fatalf("delivery %s status = %q, want %q", id, got, want)
	}
}

func seedQueueDelivery(t *testing.T, db *Database, channelID, deliveryID, kind string, enabled bool, max int, now time.Time) {
	t.Helper()
	_, err := db.Write.Exec(`INSERT INTO channels(id,name,provider_type,enabled,config_json,rate_per_second,burst,max_concurrency,timeout_ms,max_attempts,created_at_ms,updated_at_ms) VALUES(?,?,'fake',?,'{"mode":"success","delay_ms":0}',100,100,8,1000,?,?,?)`, channelID, channelID, boolInt(enabled), max, millis(now), millis(now))
	if err != nil {
		t.Fatal(err)
	}
	seedAdditionalDelivery(t, db, channelID, deliveryID, kind, max, now, nil)
}
func seedAdditionalDelivery(t *testing.T, db *Database, channelID, deliveryID, kind string, max int, now time.Time, expires *time.Time) {
	t.Helper()
	messageID := "message-" + deliveryID
	_, err := db.Write.Exec(`INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,'body','routed',?,?,?,?)`, messageID, messageID, millis(now), nullableMillis(expires), millis(now), millis(now))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Write.Exec(`INSERT INTO deliveries(id,message_id,channel_id,kind,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,'fake',1,'pending','{}','hash',?,?,?,?)`, deliveryID, messageID, channelID, kind, channelID, max, millis(now), millis(now), millis(now))
	if err != nil {
		t.Fatal(err)
	}
}

func TestClaimOrderAndBatchLeaseRollback(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "old", "normal", true, 3, now.Add(-time.Minute))
	for _, id := range []string{"future", "exhausted", "urgent", "retry"} {
		seedAdditionalDelivery(t, db, "channel", id, "normal", 3, now, nil)
	}
	_, err := db.Write.Exec(`UPDATE deliveries SET priority=CASE id WHEN 'old' THEN 0 WHEN 'urgent' THEN 1 WHEN 'retry' THEN 1 ELSE 2 END,
		attempt_count=CASE id WHEN 'exhausted' THEN max_attempts WHEN 'retry' THEN 1 ELSE 0 END,
		status=CASE id WHEN 'retry' THEN 'retry' ELSE status END,
		available_at_ms=CASE id WHEN 'future' THEN available_at_ms+1 ELSE available_at_ms END`)
	if err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(t.Context(), "channel", "owner", 2, now, now.Add(time.Minute))
	if err != nil || len(items) != 2 {
		t.Fatalf("claim: %+v %v", items, err)
	}
	var batch []queue.Completion
	for _, item := range items {
		c := queue.Completion{ChannelID: "channel", DeliveryID: item.ID, LeaseToken: item.LeaseToken, FinishedAt: now.Add(time.Second), Outcome: "success"}
		switch item.ID {
		case "urgent":
			c.PersistHealth = true
		case "retry":
			c.Outcome = "retry"
			c.AvailableAt = now.Add(time.Minute)
			c.Retryable = true
			c.HealthStatus = "degraded"
			c.ConsecutiveFailures = 1
		default:
			t.Fatalf("unexpected claim %s", item.ID)
		}
		batch = append(batch, c)
	}
	token := batch[1].LeaseToken
	batch[1].LeaseToken = "stale"
	if err := store.CompleteBatch(t.Context(), batch); !errors.Is(err, queue.ErrStaleLease) {
		t.Fatalf("stale batch: %v", err)
	}
	for _, item := range items {
		d, err := store.Get(t.Context(), item.ID)
		if err != nil || d.Status != "processing" || len(d.Attempts) != 1 || d.Attempts[0].Outcome != "running" {
			t.Fatalf("rollback: %+v %v", d, err)
		}
	}
	batch[1].LeaseToken = token
	// 投递均有效而尝试记录失配时，第一条更新同样必须整批回滚。
	if _, err := db.Write.Exec("UPDATE delivery_attempts SET lease_token='stale' WHERE delivery_id=?", batch[1].DeliveryID); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteBatch(t.Context(), batch); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("missing attempt: %v", err)
	}
	for _, item := range items {
		assertDeliveryStatus(t, db.Read, item.ID, "processing")
	}
	if _, err := db.Write.Exec("UPDATE delivery_attempts SET lease_token=? WHERE delivery_id=?", token, batch[1].DeliveryID); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteBatch(t.Context(), batch); err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"urgent": "succeeded", "retry": "retry"} {
		d, err := store.Get(t.Context(), id)
		if err != nil || d.Status != want || len(d.Attempts) != 1 || d.Attempts[0].DurationMS == nil || *d.Attempts[0].DurationMS != 1000 {
			t.Fatalf("batch result: %+v %v", d, err)
		}
	}
}

func TestClaimPlanAvoidsBacklogSort(t *testing.T) {
	db := openSQLiteDatabase(t)
	for _, query := range []string{claimDueSQL, claimTestDueSQL} {
		rows, err := db.Read.Query("EXPLAIN QUERY PLAN "+query, 1, "channel", 32)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		for rows.Next() {
			var id, parent, unused int
			var detail string
			if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(detail, "TEMP B-TREE") {
				t.Fatalf("claim sorts backlog: %s", detail)
			}
		}
		if err := rows.Err(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestExpiredBacklogIsBoundedAndCannotBeClaimed(t *testing.T) {
	db := openTestDatabase(t)
	now := time.UnixMilli(1_800_000_000_000)
	seedQueueDelivery(t, db, "channel", "valid", "normal", true, 3, now)
	// 旧投递没有有效期副本，晚于消息有效期的副本也不能放行。另两条在领取前延长或清除有效期。
	if _, err := db.Write.Exec(`
		WITH RECURSIVE seq(n) AS (VALUES(1) UNION ALL SELECT n+1 FROM seq WHERE n<131)
		INSERT INTO messages(id,request_id,content,status,scheduled_at_ms,expires_at_ms,created_at_ms,updated_at_ms)
		SELECT 'expired-'||n,'expired-'||n,'expired','routed',1,2,1,1 FROM seq;
		INSERT INTO deliveries(id,message_id,channel_id,channel_name_snapshot,provider_type_snapshot,channel_config_version,status,rendered_payload_json,payload_hash,max_attempts,available_at_ms,created_at_ms,updated_at_ms,message_expires_at_ms)
		SELECT id,id,'channel','channel','fake',1,'pending','{}','hash',3,1,1,1,
		     CASE id WHEN 'expired-1' THEN NULL WHEN 'expired-2' THEN 1900000000000 ELSE expires_at_ms END
		FROM messages WHERE expires_at_ms=2;
		UPDATE messages SET expires_at_ms=CASE WHEN id='expired-130' THEN 1900000000000 END WHERE id IN ('expired-130','expired-131')`); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	items, err := store.ClaimDue(t.Context(), "channel", "owner", 32, now, now.Add(time.Minute))
	if err != nil || len(items) != 3 {
		t.Fatalf("claim: %+v %v", items, err)
	}
	for _, id := range []string{"valid", "expired-130", "expired-131"} {
		assertDeliveryStatus(t, db.Read, id, "processing")
	}
	// 领取仅过滤过期任务，清理独立分批完成。计数与实际状态始终一致。
	assertPendingCounter(t, db, 129)
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 128 {
		t.Fatalf("first batch: %d %v", n, err)
	}
	assertPendingCounter(t, db, 1)
	next, ok, err := store.NextPendingExpiry(t.Context())
	if err != nil || !ok || next.After(now) {
		t.Fatalf("remaining expiry wake: %v %v %v", next, ok, err)
	}
	if n, err := store.ExpirePendingBatch(t.Context(), now); err != nil || n != 1 {
		t.Fatalf("last batch: %d %v", n, err)
	}
	assertPendingCounter(t, db, 0)
	if _, ok, err := store.NextPendingExpiry(t.Context()); err != nil || ok {
		t.Fatalf("unexpected next expiry: %v %v", ok, err)
	}
	var n int
	if err := db.Read.QueryRow("SELECT count(*) FROM messages WHERE status='cancelled'").Scan(&n); err != nil || n != 129 {
		t.Fatalf("cancelled=%d err=%v", n, err)
	}
}

func TestCompleteAndClaimHonorsBlockAndRollsBackInvalidPolicy(t *testing.T) {
	db := openTestDatabase(t)
	now := time.Now().Truncate(time.Millisecond)
	seedQueueDelivery(t, db, "channel", "first", "normal", true, 3, now.Add(-time.Second))
	seedAdditionalDelivery(t, db, "channel", "second", "normal", 3, now.Add(-time.Second), nil)
	seedAdditionalDelivery(t, db, "channel", "next", "normal", 3, now, nil)
	store := QueueStore{DB: db}
	req := queue.ClaimRequest{ChannelID: "channel", Owner: "worker", Limit: 2, Now: now, LeaseUntil: now.Add(time.Minute)}
	first, err := store.CompleteAndClaim(t.Context(), nil, req)
	if err != nil || len(first) != 2 {
		t.Fatalf("initial claim=%+v err=%v", first, err)
	}
	batch := []queue.Completion{
		{DeliveryID: first[0].ID, ChannelID: "channel", LeaseToken: first[0].LeaseToken, FinishedAt: now, Outcome: "permanent_failure", HealthStatus: "degraded", ConsecutiveFailures: 1, ErrorCode: "FIRST"},
		{DeliveryID: first[1].ID, ChannelID: "channel", LeaseToken: first[1].LeaseToken, FinishedAt: now, Outcome: "permanent_failure", HealthStatus: "error", ConsecutiveFailures: 2, ErrorCode: "LAST"},
	}
	if _, err := db.Write.Exec("UPDATE retry_policies SET policy_json='{}'"); err != nil {
		t.Fatal(err)
	}
	// 已预热的策略缓存不能掩盖持久化内容变化。补领失败时，前一批写回也要回滚。
	if items, err := store.CompleteAndClaim(t.Context(), batch, req); err == nil || len(items) != 0 {
		t.Fatalf("invalid policy claim=%+v err=%v", items, err)
	}
	assertDeliveryStatus(t, db.Read, "first", "processing")
	assertDeliveryStatus(t, db.Read, "next", "pending")
	assertDeliveryStatus(t, db.Read, "second", "processing")
	// 连续失败以最后一次错误为准，但较短的 Retry-After 不能缩短已有熔断。
	batch[0].BlockedUntil = now.Add(time.Minute)
	batch[1].BlockedUntil = now.Add(time.Second)
	if items, err := store.CompleteAndClaim(t.Context(), batch, req); err != nil || len(items) != 0 {
		t.Fatalf("blocked claim=%+v err=%v", items, err)
	}
	var blocked int64
	var failures int
	var code string
	if err := db.Read.QueryRow(`SELECT blocked_until_ms,consecutive_failures,last_error_code FROM channels WHERE id='channel'`).Scan(&blocked, &failures, &code); err != nil || blocked != millis(batch[0].BlockedUntil) || failures != 2 || code != "LAST" {
		t.Fatalf("blocked=%d failures=%d code=%s err=%v", blocked, failures, code, err)
	}
	assertDeliveryStatus(t, db.Read, "first", "dead")
	assertDeliveryStatus(t, db.Read, "second", "dead")
	assertDeliveryStatus(t, db.Read, "next", "pending")
	assertPendingCounter(t, db, 1)
}

func TestCompleteAndClaimMultipleTargets(t *testing.T) {
	db := openTestDatabase(t)
	now := time.Now().Truncate(time.Millisecond)
	seedQueueDelivery(t, db, "channel", "first", "normal", true, 3, now.Add(-time.Second))
	seedAdditionalDelivery(t, db, "channel", "next", "normal", 3, now, nil)
	if _, err := db.Write.Exec("UPDATE deliveries SET message_id='message-first' WHERE id='next'"); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	req := queue.ClaimRequest{ChannelID: "channel", Owner: "worker", Limit: 1, Now: now, LeaseUntil: now.Add(time.Minute)}
	first, err := store.CompleteAndClaim(t.Context(), nil, req)
	if err != nil || len(first) != 1 {
		t.Fatalf("initial claim=%+v err=%v", first, err)
	}
	next, err := store.CompleteAndClaim(t.Context(), []queue.Completion{{DeliveryID: first[0].ID, ChannelID: "channel", LeaseToken: first[0].LeaseToken, FinishedAt: now, Outcome: "success"}}, req)
	if err != nil || len(next) != 1 || next[0].ID != "next" {
		t.Fatalf("next claim=%+v err=%v", next, err)
	}
	var status string
	if err := db.Read.QueryRow("SELECT status FROM messages WHERE id='message-first'").Scan(&status); err != nil || status != "routed" {
		t.Fatalf("status=%s err=%v", status, err)
	}
	if updated, err := store.Complete(t.Context(), queue.Completion{DeliveryID: next[0].ID, ChannelID: "channel", LeaseToken: next[0].LeaseToken, FinishedAt: now, Outcome: "success"}); err != nil || !updated {
		t.Fatalf("updated=%v err=%v", updated, err)
	}
	if err := db.Read.QueryRow("SELECT status FROM messages WHERE id='message-first'").Scan(&status); err != nil || status != "completed" {
		t.Fatalf("status=%s err=%v", status, err)
	}
}

func TestConcurrentChannelCompletionsReconcileMessage(t *testing.T) {
	db := openTestDatabase(t)
	store := QueueStore{DB: db}
	now := time.Now().Truncate(time.Millisecond)
	channels := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	for _, id := range channels {
		seedQueueDelivery(t, db, id, id, "normal", true, 3, now)
	}
	if _, err := db.Write.Exec("UPDATE deliveries SET message_id='message-a'"); err != nil {
		t.Fatal(err)
	}

	var batch []queue.Completion
	for _, id := range channels {
		items, err := store.ClaimDue(t.Context(), id, "worker", 1, now, now.Add(time.Minute))
		if err != nil || len(items) != 1 {
			t.Fatalf("claim %s: items=%d err=%v", id, len(items), err)
		}
		batch = append(batch, queue.Completion{DeliveryID: id, MessageID: items[0].MessageID, ChannelID: id, LeaseToken: items[0].LeaseToken, FinishedAt: now, Outcome: "success"})
	}
	// 同一消息的不同通道同时写回。最后一个提交的事务必须看到其他通道的结果。
	start := make(chan struct{})
	var wg sync.WaitGroup
	for _, item := range batch {
		wg.Go(func() {
			<-start
			ok, err := store.Complete(t.Context(), item)
			if err != nil || !ok {
				t.Errorf("complete %s: updated=%t err=%v", item.ChannelID, ok, err)
			}
		})
	}
	close(start)
	wg.Wait()
	var status string
	if err := db.Read.QueryRow("SELECT status FROM messages WHERE id='message-a'").Scan(&status); err != nil || status != "completed" {
		t.Fatalf("status=%s err=%v", status, err)
	}
	assertPendingCounter(t, db, 0)
}

func TestGroupedCycleIsolatesStaleLease(t *testing.T) {
	db := openTestDatabase(t)
	store := QueueStore{DB: db}
	now := time.Now()
	// 同一轮有一个租约失效。其他通道应正常完成并只领取各自预留的下一条任务。
	type input struct {
		req      queue.ClaimRequest
		finished []queue.Completion
	}
	var inputs []input
	for _, channel := range []string{"a", "b", "c", "d", "e", "f", "g", "h"} {
		seedQueueDelivery(t, db, channel, channel+"1", "normal", true, 3, now)
		items, err := store.ClaimDue(t.Context(), channel, "worker", 1, now, now.Add(time.Minute))
		if err != nil || len(items) != 1 {
			t.Fatalf("setup claim: %v %v", items, err)
		}
		seedAdditionalDelivery(t, db, channel, channel+"2", "normal", 3, now, nil)
		inputs = append(inputs, input{
			queue.ClaimRequest{ChannelID: channel, Owner: "worker", Limit: 1, Now: now, LeaseUntil: now.Add(time.Minute)},
			[]queue.Completion{{ChannelID: channel, DeliveryID: items[0].ID, LeaseToken: items[0].LeaseToken, Outcome: "success", FinishedAt: now}},
		})
	}
	// 其余七个通道属于同一条消息。并行完成后，最后一个事务必须能看到其他通道的结果。
	if _, err := db.Write.Exec("UPDATE deliveries SET message_id='message-b1' WHERE id IN ('c1','d1','e1','f1','g1','h1')"); err != nil {
		t.Fatal(err)
	}
	inputs[0].finished[0].LeaseToken = "wrong"
	// 同一组还可能有只做首次领取的通道。回滚后它仍需领到自己的任务，且只记录一次尝试。
	seedQueueDelivery(t, db, "new", "new2", "normal", true, 3, now)
	inputs = append(inputs, input{req: queue.ClaimRequest{ChannelID: "new", Owner: "worker", Limit: 1, Now: now, LeaseUntil: now.Add(time.Minute)}})
	if !db.Postgres() {
		// 模拟前一批正在写回。普通通道和原生通道必须进入同一个待提交组，
		// 以免调度时序碰巧拆开请求，掩盖整批回滚时的租约隔离错误。
		db.cycleWriter.Lock()
	}
	start := make(chan struct{})
	var workers sync.WaitGroup
	for i, c := range inputs {
		workers.Go(func() {
			<-start
			claim := store.GroupedCycle
			if i%2 == 1 || len(c.finished) == 0 {
				claim = store.CompleteAndClaim
			}
			items, err := claim(t.Context(), c.finished, c.req)
			if i == 0 {
				if !errors.Is(err, queue.ErrStaleLease) || len(items) != 0 {
					t.Errorf("stale claim=%v error=%v", items, err)
				}
				return
			}
			if err != nil || len(items) != 1 || items[0].ID != c.req.ChannelID+"2" {
				t.Errorf("channel %s received %v err=%v", c.req.ChannelID, items, err)
			}
		})
	}
	close(start)
	if !db.Postgres() {
		deadline := time.Now().Add(3 * time.Second)
		for {
			db.groupMu.Lock()
			ready := db.group != nil && len(db.group.requests) == len(inputs)
			db.groupMu.Unlock()
			if ready {
				break
			}
			if time.Now().After(deadline) {
				t.Error("channels did not join the waiting batch")
				break
			}
			time.Sleep(time.Millisecond)
		}
		db.cycleWriter.Unlock()
	}
	workers.Wait()
	fresh, err := store.Get(t.Context(), "new2")
	if err != nil || fresh.Status != "processing" || len(fresh.Attempts) != 1 {
		t.Fatalf("first claim after rollback: %+v err=%v", fresh, err)
	}
	var status string
	if err := db.Read.QueryRow("SELECT status FROM messages WHERE id='message-b1'").Scan(&status); err != nil || status != "completed" {
		t.Fatalf("shared message status=%q err=%v", status, err)
	}
	var complete, attempts int
	if err := db.Read.QueryRow("SELECT count(*),sum(attempt_count) FROM deliveries WHERE status='succeeded'").Scan(&complete, &attempts); err != nil || complete != 7 || attempts != 7 {
		t.Fatalf("complete=%d attempts=%d err=%v", complete, attempts, err)
	}
}

func TestAgentRefillRequiresValidLeasesAndPreservesRetryAfter(t *testing.T) {
	db := openTestDatabase(t)
	now := time.Now().Truncate(time.Millisecond)
	seedQueueDelivery(t, db, "ch", "first", "normal", true, 3, now)
	seedAdditionalDelivery(t, db, "ch", "second", "normal", 3, now, nil)
	// 一个批次允许包含历史策略，领取结果和 Agent 预留顺序必须逐项对应。
	other := retrypolicy.Default()
	other.JitterPercent = 7
	raw, err := json.Marshal(other)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Write.Exec("INSERT INTO retry_policies(id,policy_json,policy_hash,created_at_ms) VALUES('other',?,'other',0)", string(raw)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Write.Exec("UPDATE deliveries SET retry_policy_id='other' WHERE id='second'"); err != nil {
		t.Fatal(err)
	}
	store := QueueStore{DB: db}
	req := queue.ClaimRequest{ChannelID: "ch", AgentGroup: "default", ConfigVersion: 1, Owner: "worker", AgentIDs: []string{"one", "two"}, Limit: 2, Now: now, LeaseUntil: now.Add(time.Minute)}
	jobs, err := store.CompleteAndClaim(t.Context(), nil, req)
	if err != nil || len(jobs) != 2 {
		t.Fatalf("claim %v %v", jobs, err)
	}
	for i, job := range jobs {
		item, err := store.Get(t.Context(), job.ID)
		jitter := retrypolicy.Default().JitterPercent
		if job.ID == "second" {
			jitter = other.JitterPercent
		}
		if err != nil || len(item.Attempts) != 1 || item.Attempts[0].AgentID != req.AgentIDs[i] || job.RetryPolicy.JitterPercent != jitter {
			t.Fatalf("job=%+v attempts=%+v err=%v", job, item.Attempts, err)
		}
	}
	seedAdditionalDelivery(t, db, "ch", "next", "normal", 3, now, nil)
	batch := []queue.Completion{
		{DeliveryID: jobs[0].ID, MessageID: jobs[0].MessageID, LeaseToken: jobs[0].LeaseToken, ChannelID: "ch", Outcome: "retry", FinishedAt: now, HealthStatus: "degraded", BlockedUntil: now.Add(time.Minute), AvailableAt: now.Add(time.Minute)},
		{DeliveryID: jobs[1].ID, MessageID: jobs[1].MessageID, LeaseToken: jobs[1].LeaseToken, ChannelID: "ch", Outcome: "success", FinishedAt: req.LeaseUntil, PersistHealth: true},
	}
	if next, err := store.CompleteAndClaim(t.Context(), batch, req); !errors.Is(err, queue.ErrStaleLease) || len(next) != 0 {
		t.Fatalf("expired %v %v", next, err)
	}
	assertDeliveryStatus(t, db.Read, jobs[0].ID, "processing")
	batch[1].FinishedAt = now
	// 即使租约有效，消息与投递不对应也必须回滚整批，不能汇总到另一条消息。
	batch[1].MessageID = jobs[0].MessageID
	if next, err := store.CompleteAndClaim(t.Context(), batch, req); !errors.Is(err, queue.ErrStaleLease) || len(next) != 0 {
		t.Fatalf("mismatched message %v %v", next, err)
	}
	assertDeliveryStatus(t, db.Read, jobs[0].ID, "processing")
	batch[1].MessageID = jobs[1].MessageID
	if next, err := store.CompleteAndClaim(t.Context(), batch, req); err != nil || len(next) != 0 {
		t.Fatalf("blocked %v %v", next, err)
	}
	assertDeliveryStatus(t, db.Read, "next", "pending")
}
