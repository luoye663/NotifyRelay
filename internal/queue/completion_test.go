package queue

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/fake"
)

type staleBatchStore struct {
	Store
	batches int
}

func (s *staleBatchStore) CompleteBatch(context.Context, []Completion) error {
	s.batches++
	return ErrStaleLease
}

func (s *staleBatchStore) Complete(_ context.Context, c Completion) (bool, error) {
	return c.DeliveryID != "stale", nil
}

func TestBatchFallbackIgnoresStaleSuccessWhenCountingFailures(t *testing.T) {
	store := &staleBatchStore{}
	stale, current := &testReservation{}, &testReservation{}
	var events []Completion
	m := &Manager{store: store, logger: slog.New(slog.DiscardHandler), onCompleted: func(c Completion) { events = append(events, c) }}
	r := &runtime{manager: m, health: runtimeHealth{failures: 2}}
	now := time.Now()
	r.flush([]sendOutcome{
		{item: ClaimedDelivery{ID: "stale", slot: stale}, result: providers.SendResult{Success: true}, finished: now},
		{item: ClaimedDelivery{ID: "current", slot: current}, result: providers.SendResult{HTTPStatus: 400}, finished: now},
	})
	if stale.committed != 0 || current.committed != 1 {
		t.Fatalf("acknowledgments: stale=%d current=%d", stale.committed, current.committed)
	}
	if store.batches != 1 || len(events) != 1 || events[0].DeliveryID != "current" || events[0].ConsecutiveFailures != 3 || r.health.failures != 3 {
		t.Fatalf("batches=%d events=%+v health=%+v", store.batches, events, r.health)
	}
}

type cycleRecorder struct {
	req ClaimRequest
	Store
	limit   int
	commits int
	err     error
}

func (s *cycleRecorder) CompleteBatch(context.Context, []Completion) error {
	s.commits++
	return nil
}

func (s *cycleRecorder) CompleteAndClaim(_ context.Context, _ []Completion, req ClaimRequest) ([]ClaimedDelivery, error) {
	s.limit = req.Limit
	s.req = req
	if s.err != nil {
		return nil, s.err
	}
	return []ClaimedDelivery{{ID: "next"}}, nil
}

func TestPartialCycleReservesOnlyReturnedSlotsAndRefundsUnusedTokens(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	now := time.Now()
	recorder := &cycleRecorder{}
	m := &Manager{store: recorder, logger: slog.New(slog.DiscardHandler), clock: clock.Fixed{Time: now}}
	r := &runtime{ctx: ctx, manager: m, channel: Channel{MaxConcurrency: 8}, limiter: newTokenBucket(1, 4, now), inflight: 8}
	batch := make([]Completion, 3)
	next, err := r.commitBatch(t.Context(), recorder, batch)
	if err != nil || len(next) != 1 || recorder.limit != 3 || r.limiter.tokens != 3 {
		t.Fatalf("next=%v limit=%d tokens=%v err=%v", next, recorder.limit, r.limiter.tokens, err)
	}
	recorder.err = errors.New("claim failed")
	next, err = r.commitBatch(t.Context(), recorder, batch)
	if err != nil || len(next) != 0 || recorder.commits != 1 || r.limiter.tokens != 3 {
		t.Fatalf("fallback: commits=%d tokens=%v err=%v", recorder.commits, r.limiter.tokens, err)
	}
	cancel()
	recorder.limit = 0
	_, err = r.commitBatch(t.Context(), recorder, batch)
	if err != nil || recorder.limit != 0 || recorder.commits != 2 {
		t.Fatalf("shutdown: %+v err=%v", recorder, err)
	}
}

type replacedProvider struct{ fake.Provider }

func (replacedProvider) Send(context.Context, any, providers.RenderedPayload) providers.SendResult {
	return providers.SendResult{ProviderCode: "NEW_POLICY"}
}

func TestSendUsesReplacementProviderWithoutChannelReload(t *testing.T) {
	registry := providers.NewRegistry()
	if err := registry.Register(fake.New()); err != nil {
		t.Fatal(err)
	}
	r := runtime{manager: &Manager{providers: registry, workCtx: t.Context()}, channel: Channel{ProviderType: "fake", ConfigJSON: `{"mode":"success","delay_ms":0}`, TimeoutMS: 1000}}
	item := ClaimedDelivery{PayloadJSON: "{}"}
	if res := r.send(item); !res.Success {
		t.Fatalf("first send: %+v", res)
	}
	updated := providers.NewRegistry()
	if err := updated.Register(replacedProvider{}); err != nil {
		t.Fatal(err)
	}
	registry.Replace(updated)
	if res := r.send(item); res.ProviderCode != "NEW_POLICY" {
		t.Fatalf("replacement send: %+v", res)
	}
}

type testReservation struct {
	Slot
	released, committed int
}

func (s *testReservation) Commit(Completion) { s.committed++ }
func (s *testReservation) ID() string        { return "node" }
func (s *testReservation) Release()          { s.released++ }

type testDispatcher struct {
	Dispatcher
	slots []Slot
}

func (d testDispatcher) Reserve(_ string, limit int, _ string, _ func()) []Slot {
	return d.slots[:min(limit, len(d.slots))]
}

func TestRemoteCycleSharesCapacityAndRefundsRollback(t *testing.T) {
	now := time.Now()
	first, second := &testReservation{}, &testReservation{}
	store := &cycleRecorder{}
	m := &Manager{store: store, logger: slog.New(slog.DiscardHandler), clock: clock.Fixed{Time: now}, dispatcher: testDispatcher{slots: []Slot{first, second}}}
	r := &runtime{ctx: t.Context(), manager: m, channel: Channel{ID: "channel", AgentGroup: "group", ConfigVersion: 5}, limiter: newTokenBucket(1, 4, now)}
	for _, failure := range []error{errors.New("rollback"), ErrStaleLease, nil} {
		store.err = failure
		next, err := r.commitBatch(t.Context(), store, make([]Completion, 3))
		if store.limit != 2 || second.released != 1 || store.req.AgentGroup != "group" || store.req.ConfigVersion != 5 || len(store.req.AgentIDs) != 2 || store.req.AgentIDs[0] != "node" {
			t.Fatalf("reservation %+v", store)
		}
		if failure != nil {
			if len(next) != 0 || first.released != 1 || r.limiter.tokens != 4 || errors.Is(err, ErrStaleLease) != errors.Is(failure, ErrStaleLease) {
				t.Fatalf("rollback %v %v", next, err)
			}
		} else if err != nil || len(next) != 1 || next[0].slot != first || first.released != 0 || r.limiter.tokens != 3 {
			t.Fatalf("commit %v %v", next, err)
		}
		first.released, second.released = 0, 0
	}
	// 提交结果未知时归还补领预留，不得拆批重写、确认 Agent 或提前更新通道健康。
	store.err = ErrCommitUnknown
	old := &testReservation{}
	r.health.failures = 1
	next := r.flush([]sendOutcome{{item: ClaimedDelivery{ID: "uncertain", slot: old}, result: providers.SendResult{Success: true}, finished: now}})
	if len(next) != 0 || first.released != 1 || old.committed != 0 || store.commits != 1 || r.health.failures != 1 || r.limiter.tokens != 3 {
		t.Fatalf("uncertain commit: slots=%+v ack=%+v commits=%d health=%+v", first, old, store.commits, r.health)
	}
	m.dispatcher = testDispatcher{}
	_, err := r.commitBatch(t.Context(), store, make([]Completion, 1))
	if err != nil || store.commits != 2 || r.limiter.tokens != 3 {
		t.Fatalf("offline %+v %v", store, err)
	}
}
