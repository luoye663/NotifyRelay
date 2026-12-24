package push

import (
	"errors"
	"log/slog"
	"net"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

func TestListenerFollowsCommittedSettings(t *testing.T) {
	db, keys := fixture(t, 2)
	occupied, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer occupied.Close()
	addr := occupied.Addr().String()
	s := New(db, keys, Options{Bind: addr, MaxConnections: 8}, observability.NewMetrics().Registry, slog.Default())
	t.Cleanup(s.Close)
	store := storage.ManagementStore{DB: db}
	manager := management.New(store, clock.System{})
	manager.SetPrepareSettings(func(settings management.Settings) (func(bool), error) {
		return s.Prepare(settings.PushEnabled, settings.PushPublicAddr)
	})
	cfg, err := manager.Settings(t.Context())
	if err != nil || cfg.PushEnabled || s.Enabled() {
		t.Fatalf("invalid initial state: %+v %v", cfg, err)
	}
	save := func() error {
		_, err := manager.UpdateSettings(t.Context(), cfg, management.Actor{ID: "admin"})
		return err
	}
	offline := func() {
		t.Helper()
		current, err := store.RuntimeSettings(t.Context())
		if err != nil || current.PushEnabled || s.Enabled() {
			t.Fatalf("push unexpectedly enabled: %+v %v", current, err)
		}
		if _, err := s.Pair(t.Context(), "ch-1", channels.Actor{}); !errors.Is(err, ErrState) {
			t.Fatalf("pairing while disabled: %v", err)
		}
		if conn, err := net.DialTimeout("tcp", addr, time.Second); err == nil {
			conn.Close()
			t.Fatal("listener still accepts connections")
		}
	}
	cfg.PushEnabled = true
	if err := save(); !errors.Is(err, management.ErrPushAddress) {
		t.Fatalf("accepted missing address: %v", err)
	}
	cfg.PushPublicAddr = addr
	if err := save(); !errors.Is(err, ErrListen) {
		t.Fatalf("did not report occupied port: %v", err)
	}
	occupied.Close()
	offline()
	// 模拟预留端口成功后 SQLite 写入失败。旧配置和已预留的端口都要回滚。
	if _, err := db.Write.Exec("CREATE TRIGGER fail_save BEFORE INSERT ON app_settings BEGIN SELECT RAISE(ABORT, 'failed'); END"); err != nil {
		t.Fatal(err)
	}
	if err := save(); err == nil {
		t.Fatal("expected a storage error")
	}
	offline()
	if _, err := db.Write.Exec("DROP TRIGGER fail_save"); err != nil {
		t.Fatal(err)
	}
	if err := save(); err != nil {
		t.Fatal(err)
	}
	cred, salt := invite(t, s, "ch-0")
	client := connect(t, cred, salt)
	defer client.Close()
	receive(t, client, wire.SyncEnd, nil)
	cfg.PushPublicAddr = "mobile.example.org:443"
	if err := save(); err != nil {
		t.Fatal(err)
	}
	other, _ := invite(t, s, "ch-1")
	if other.Address != cfg.PushPublicAddr {
		t.Fatalf("pairing address = %q", other.Address)
	}
	send(t, client, wire.Ping, nil)
	receive(t, client, wire.Pong, nil)

	for range 3 {
		cfg.PushEnabled = false
		if err := save(); err != nil {
			t.Fatal(err)
		}
		var reason pb.Disconnect
		receive(t, client, wire.Disconnect, &reason)
		client.Close()
		if reason.Reason != "shutdown" {
			t.Fatalf("unexpected disconnect: %q", reason.Reason)
		}
		offline()
		if err := enqueue(db, "ch-0"); err != nil {
			t.Fatal(err)
		}
		if err := (storage.QueueStore{DB: db}).CompleteBatch(t.Context(), claim(t, db, "ch-0", 1)); err != nil {
			t.Fatal(err)
		}
		cfg.PushEnabled = true
		if err := save(); err != nil {
			t.Fatal(err)
		}
		persisted, err := store.RuntimeSettings(t.Context())
		if err != nil || !persisted.PushEnabled || persisted.PushPublicAddr != cfg.PushPublicAddr {
			t.Fatalf("lost settings: %+v %v", persisted, err)
		}
		client = connect(t, cred, nil)
		var item pb.Push
		receive(t, client, wire.Push, &item)
		receive(t, client, wire.SyncEnd, nil)
		send(t, client, wire.Ack, &pb.Receipt{DeliveryIds: []string{item.DeliveryId}})
		receiptOK(t, client, 3)
		status(t, db, item.DeliveryId, "received")
	}
	client.Close()
	s.Close()
	if err := save(); !errors.Is(err, ErrListen) {
		t.Fatalf("restarted during shutdown: %v", err)
	}
}
