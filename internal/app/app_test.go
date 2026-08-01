package app

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/yourname/notifyrelay/internal/clock"
	"github.com/yourname/notifyrelay/internal/httpapi"
	"github.com/yourname/notifyrelay/internal/ids"
	"github.com/yourname/notifyrelay/internal/secrets"
	"github.com/yourname/notifyrelay/internal/storage/sqlite"
)

func TestSignalContextShutsDownServer(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("Listen() error = %v", err)
	}
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	database := openTestDatabase(t)
	application, err := New(logger, clock.System{}, ids.Fixed("request-id"), database, testSecretManager(t), time.UTC, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- application.Serve(ctx, listener) }()

	client := &http.Client{Timeout: time.Second}
	deadline := time.Now().Add(2 * time.Second)
	for {
		response, requestErr := client.Get("http://" + listener.Addr().String() + "/healthz")
		if requestErr == nil {
			_ = response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("server did not become available: %v", requestErr)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve() error = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("server did not stop after signal context cancellation")
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after shutdown")
	}
}

func openTestDatabase(t *testing.T) *sqlite.Database {
	t.Helper()
	database, err := sqlite.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("open test database: %v", err)
	}
	t.Cleanup(func() {
		if err := database.Close(); err != nil {
			t.Errorf("close test database: %v", err)
		}
	})
	return database
}

func TestReadinessIncludesDatabaseHealth(t *testing.T) {
	database, err := sqlite.Open(context.Background(), t.TempDir())
	if err != nil {
		t.Fatalf("Open() error = %v", err)
	}
	application, err := New(slog.New(slog.NewJSONHandler(io.Discard, nil)), clock.System{}, ids.Fixed("request-id"), database, testSecretManager(t), time.UTC, httpapi.Config{BindLoopback: true})
	if err != nil {
		t.Fatal(err)
	}
	application.ready.Store(true)
	if err := application.queue.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = application.queue.Close(ctx)
	})
	if !application.Ready(context.Background()) {
		t.Fatal("application is not ready with a healthy current database")
	}
	if err := database.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}
	if application.Ready(context.Background()) {
		t.Fatal("application remained ready after database closed")
	}
}

func testSecretManager(t *testing.T) *secrets.Manager {
	t.Helper()
	manager, err := secrets.NewManager(make([]byte, 32))
	if err != nil {
		t.Fatal(err)
	}
	return manager
}
