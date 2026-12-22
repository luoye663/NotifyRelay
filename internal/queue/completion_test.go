package queue

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/providers"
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
	var events []Completion
	m := &Manager{store: store, logger: slog.New(slog.DiscardHandler), onCompleted: func(c Completion) { events = append(events, c) }}
	r := &runtime{manager: m, health: runtimeHealth{failures: 2}}
	now := time.Now()
	r.flush([]sendOutcome{
		{item: ClaimedDelivery{ID: "stale"}, result: providers.SendResult{Success: true}, finished: now},
		{item: ClaimedDelivery{ID: "current"}, result: providers.SendResult{HTTPStatus: 400}, finished: now},
	})
	if store.batches != 1 || len(events) != 1 || events[0].DeliveryID != "current" || events[0].ConsecutiveFailures != 3 || r.health.failures != 3 {
		t.Fatalf("batches=%d events=%+v health=%+v", store.batches, events, r.health)
	}
}
