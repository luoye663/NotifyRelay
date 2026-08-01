package public

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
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

func TestFullWriterQueueReturns503WithoutFalse202(t *testing.T) {
	ctx := context.Background()
	db, err := storage.Open(ctx, t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	value := "nr_live_queue-test"
	hash := sha256.Sum256([]byte(value))
	now := time.Now().UnixMilli()
	if _, err = db.Write.Exec(`INSERT INTO api_tokens(id,name,token_prefix,token_hash,scopes_json,rate_per_second,burst,created_at_ms,updated_at_ms) VALUES('token','queue','prefix',?,'["messages:send"]',1000,1000,?,?)`, hash[:], now, now); err != nil {
		t.Fatal(err)
	}
	store := &httpBlockingStore{started: make(chan struct{}), release: make(chan struct{})}
	registry := routing.NewRegistry(httpEmptyLoader{})
	_ = registry.Reload(ctx)
	writer := ingest.NewWriter(store, registry, templates.NewEngine(time.UTC), builtin.MustRegistry(), clock.System{}, ids.NewULIDGenerator(), 1)
	defer writer.Close(ctx)
	handler := New(auth.NewService(storage.AuthStore{DB: db}, clock.System{}, ids.NewULIDGenerator()), writer, clock.System{}).Routes()
	request := func() int {
		req := httptest.NewRequest(http.MethodPost, "/messages", strings.NewReader(`{"content":"body"}`))
		req.Header.Set("Authorization", "Bearer "+value)
		req.Header.Set("Content-Type", "application/json")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		return response.Code
	}
	first := make(chan int, 1)
	go func() { first <- request() }()
	<-store.started
	second := make(chan int, 1)
	go func() { second <- request() }()
	time.Sleep(10 * time.Millisecond)
	if status := request(); status != http.StatusServiceUnavailable {
		t.Fatalf("full queue status=%d, want 503", status)
	}
	close(store.release)
	if status := <-first; status != http.StatusAccepted {
		t.Fatalf("first status=%d", status)
	}
	if status := <-second; status != http.StatusAccepted {
		t.Fatalf("second status=%d", status)
	}
}

type httpEmptyLoader struct{}

func (httpEmptyLoader) LoadEnabled(context.Context) ([]routing.Rule, error) { return nil, nil }

type httpBlockingStore struct {
	started, release chan struct{}
	once             sync.Once
}

func (s *httpBlockingStore) DirectTargets(context.Context, []string) ([]routing.Target, error) {
	return nil, nil
}
func (s *httpBlockingStore) Persist(_ context.Context, commands []ingest.PreparedCommand) []ingest.Result {
	s.once.Do(func() { close(s.started) })
	<-s.release
	results := make([]ingest.Result, len(commands))
	for index, command := range commands {
		message := command.Messages[0]
		results[index].Messages = []ingest.MessageResult{{MessageID: message.ID, Status: message.Status}}
	}
	return results
}
func (s *httpBlockingStore) Status(context.Context, string, string) (ingest.MessageStatus, error) {
	return ingest.MessageStatus{}, nil
}
func (s *httpBlockingStore) Protected(context.Context, bool) error { return nil }
