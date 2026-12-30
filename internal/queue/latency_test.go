package queue_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

func openPostgresProbe(t *testing.T) (*storage.Database, *testdb.LatencyProbe) {
	t.Helper()
	opts := testdb.Options(t)
	if opts.Driver != config.Postgres {
		t.Skip("requires PostgreSQL")
	}
	wire := testdb.DelayPostgres(t, &opts, 0)
	db, err := storage.OpenWith(t.Context(), t.TempDir(), opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db, wire
}

// 先等调度器确认库中没有在途任务，确保恢复完全依赖本次领取。缩短测试租约。
type shortLeaseStore struct {
	storage.QueueStore
	idle chan struct{}
}

func (s shortLeaseStore) NextLeaseExpiry(ctx context.Context) (time.Time, bool, error) {
	next, ok, err := s.QueueStore.NextLeaseExpiry(ctx)
	if !ok && err == nil {
		select {
		case s.idle <- struct{}{}:
		default:
		}
	}
	return next, ok, err
}

func (s shortLeaseStore) ClaimDue(ctx context.Context, channelID, owner string, limit int, now, _ time.Time) ([]queue.ClaimedDelivery, error) {
	return s.QueueStore.ClaimDue(ctx, channelID, owner, limit, now, now.Add(200*time.Millisecond))
}

func TestPostgresLostCommitResponseWakesIdleLeaseRecovery(t *testing.T) {
	db, wire := openPostgresProbe(t)
	store := shortLeaseStore{QueueStore: storage.QueueStore{DB: db}, idle: make(chan struct{}, 1)}
	manager := newManagerWithStore(t, store, successProvider())
	startManager(t, manager)
	waitSignal(t, store.idle, "idle lease scheduler")
	now := time.Now()
	seedRuntimeChannel(t, db, "ch", true, `{"mode":"success","delay_ms":0}`, 1, now)
	seedRuntimeDelivery(t, db, "ch", "first", "normal", now)
	if _, err := db.Write.Exec("UPDATE deliveries SET max_attempts=1 WHERE id='first'"); err != nil {
		t.Fatal(err)
	}
	wire.DropCommit()
	if err := manager.Reload(t.Context()); err != nil {
		t.Fatal(err)
	}
	waitStatus(t, db, "first", "dead")
	item, err := store.Get(t.Context(), "first")
	if err != nil || len(item.Attempts) != 1 || item.Attempts[0].Outcome != "abandoned" {
		t.Fatalf("lost claim attempts=%+v err=%v", item.Attempts, err)
	}
}

func TestPostgresLostCommitResponsePreservesRefillLease(t *testing.T) {
	db, wire := openPostgresProbe(t)
	now := time.Now()
	seedRuntimeChannel(t, db, "ch", true, `{}`, 3, now)
	seedRuntimeDelivery(t, db, "ch", "first", "normal", now.Add(-time.Second))
	seedRuntimeDelivery(t, db, "ch", "next", "normal", now)
	store := storage.QueueStore{DB: db}
	req := queue.ClaimRequest{ChannelID: "ch", Owner: "owner", Limit: 1, Now: now, LeaseUntil: now.Add(time.Minute)}
	first, err := store.CompleteAndClaim(t.Context(), nil, req)
	if err != nil || len(first) != 1 || first[0].ID != "first" {
		t.Fatalf("initial claim: %+v %v", first, err)
	}
	wire.DropCommit()
	batch := []queue.Completion{{ChannelID: "ch", DeliveryID: "first", LeaseToken: first[0].LeaseToken, Outcome: "success", FinishedAt: now}}
	jobs, err := store.CompleteAndClaim(t.Context(), batch, req)
	if !errors.Is(err, queue.ErrCommitUnknown) || len(jobs) != 0 {
		t.Fatalf("lost commit: jobs=%v err=%v", jobs, err)
	}
	// 在新连接核对真实结果。未启动的补领任务保留原租约，不能马上重复领取。
	assertStatus(t, db, "first", "succeeded")
	assertStatus(t, db, "next", "processing")
	if jobs, err := store.CompleteAndClaim(t.Context(), nil, req); err != nil || len(jobs) != 0 {
		t.Fatalf("duplicate claim: jobs=%v err=%v", jobs, err)
	}
}
