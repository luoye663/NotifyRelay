package admin

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/events"
)

type lockedStreamWriter struct {
	mu     sync.Mutex
	header http.Header
	status int
	body   bytes.Buffer
}

func newLockedStreamWriter() *lockedStreamWriter     { return &lockedStreamWriter{header: http.Header{}} }
func (w *lockedStreamWriter) Header() http.Header    { return w.header }
func (w *lockedStreamWriter) WriteHeader(status int) { w.mu.Lock(); w.status = status; w.mu.Unlock() }
func (w *lockedStreamWriter) Write(value []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.Write(value)
}
func (w *lockedStreamWriter) Flush() {}
func (w *lockedStreamWriter) String() string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.body.String()
}

func eventRequest(ctx context.Context) *http.Request {
	request := httptest.NewRequest(http.MethodGet, "/events", nil).WithContext(ctx)
	return request.WithContext(context.WithValue(request.Context(), sessionKey{}, auth.Session{ID: "session-1", UserID: "admin-1"}))
}

func TestSSEConnectionLimitHeartbeatEventsAndRelease(t *testing.T) {
	bus := events.NewBus()
	handler := &Handler{events: bus, sseBySession: map[string]int{}, sseHeartbeat: 10 * time.Millisecond}
	cancels := []context.CancelFunc{}
	for range 3 {
		ctx, cancel := context.WithCancel(context.Background())
		cancels = append(cancels, cancel)
		go handler.streamEvents(newLockedStreamWriter(), eventRequest(ctx))
	}
	deadline := time.Now().Add(time.Second)
	for {
		handler.sseMu.Lock()
		count := handler.sseBySession["session-1"]
		handler.sseMu.Unlock()
		if count == 3 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("three streams did not connect")
		}
		time.Sleep(time.Millisecond)
	}
	limited := httptest.NewRecorder()
	handler.streamEvents(limited, eventRequest(context.Background()))
	if limited.Code != http.StatusTooManyRequests {
		t.Fatalf("fourth status = %d", limited.Code)
	}
	cancels[0]()
	for {
		handler.sseMu.Lock()
		count := handler.sseBySession["session-1"]
		handler.sseMu.Unlock()
		if count == 2 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stream slot was not released")
		}
		time.Sleep(time.Millisecond)
	}
	ctx, replacementCancel := context.WithCancel(context.Background())
	replacement := newLockedStreamWriter()
	done := make(chan struct{})
	go func() { handler.streamEvents(replacement, eventRequest(ctx)); close(done) }()
	time.Sleep(25 * time.Millisecond)
	bus.Publish(events.Event{Type: "delivery.updated", At: time.Now(), Data: map[string]any{"delivery_id": "delivery-1"}})
	time.Sleep(10 * time.Millisecond)
	replacementCancel()
	<-done
	body := replacement.String()
	if !strings.Contains(body, ": heartbeat") || !strings.Contains(body, "event: delivery.updated") || !strings.Contains(body, "delivery-1") {
		t.Fatalf("stream body = %q", body)
	}
	for _, cancel := range cancels[1:] {
		cancel()
	}
}
