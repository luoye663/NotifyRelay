package push

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/channels"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/maintenance"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
)

func receive(t *testing.T, c *wire.Client, want byte, msg proto.Message) {
	t.Helper()
	if err := c.SetReadDeadline(time.Now().Add(4 * time.Second)); err != nil {
		t.Fatal(err)
	}
	f, err := c.In.Read(c, wire.MaxBody)
	if err != nil || f.Type != want {
		t.Fatalf("received type=%d want=%d err=%v", f.Type, want, err)
	}
	if msg != nil {
		if err := proto.Unmarshal(f.Body, msg); err != nil {
			t.Fatal(err)
		}
	}
}

func send(t *testing.T, c *wire.Client, typ byte, msg proto.Message) {
	t.Helper()
	if err := c.Out.Write(c, typ, msg); err != nil {
		t.Fatal(err)
	}
}

func receiptOK(t *testing.T, c *wire.Client, seq uint64) {
	t.Helper()
	var ok pb.ReceiptOk
	receive(t, c, wire.ReceiptOK, &ok)
	if ok.RequestSequence != seq {
		t.Fatalf("confirmed seq=%d want=%d", ok.RequestSequence, seq)
	}
}

func rejected(t *testing.T, cred wire.Credential, salt []byte) {
	t.Helper()
	if c, err := wire.Dial(t.Context(), cred, salt, &pb.Auth{}); err == nil {
		c.Close()
		t.Fatal("unexpected authentication success")
	}
}

func TestPairingAndSessionReplacement(t *testing.T) {
	db, keys := fixture(t, 1)
	s, stop := startServer(t, db, keys)
	const ch = "ch-0"
	if err := enqueue(db, ch); !errors.Is(err, channels.ErrUnpaired) {
		t.Fatalf("test before pairing: %v", err)
	}
	cred, salt := invite(t, s, ch)
	if err := s.Manage(t.Context(), ch, "cancel", channels.Actor{}); err != nil {
		t.Fatal(err)
	}
	rejected(t, cred, salt)
	cred, salt = invite(t, s, ch)
	if _, err := db.Write.Exec("UPDATE push_devices SET pair_until_ms=1"); err != nil {
		t.Fatal(err)
	}
	rejected(t, cred, salt)
	cred, salt = invite(t, s, ch)
	bad := cred
	bad.Key = make([]byte, 32)
	rejected(t, bad, salt)

	results := make(chan *wire.Client, 8)
	for range cap(results) {
		go func() {
			c, _ := wire.Dial(t.Context(), cred, salt, &pb.Auth{Network: "wifi"})
			results <- c
		}()
	}
	var first *wire.Client
	for range cap(results) {
		if c := <-results; c != nil {
			defer c.Close()
			if first != nil {
				t.Fatal("pairing code accepted twice")
			}
			first = c
		}
	}
	if first == nil || first.Config.HeartbeatSeconds != 300 {
		t.Fatal("expected exactly one paired Wi-Fi client")
	}
	receive(t, first, wire.SyncEnd, nil)
	rejected(t, cred, salt)
	rejected(t, bad, nil)
	if _, err := s.Pair(t.Context(), ch, channels.Actor{}); !errors.Is(err, ErrState) {
		t.Fatalf("overwrote active device: %v", err)
	}
	second := connect(t, cred, nil)
	defer second.Close()
	var reason pb.Disconnect
	receive(t, first, wire.Disconnect, &reason)
	if reason.Reason != "replaced" || reason.RetryAfterSeconds != 0 {
		t.Fatal("replaced device should pause reconnect")
	}
	receive(t, second, wire.SyncEnd, nil)
	send(t, second, wire.Config, &pb.Config{HeartbeatSeconds: 420})
	var cfg pb.Config
	receive(t, second, wire.Config, &cfg)
	send(t, second, wire.Ping, nil)
	receive(t, second, wire.Pong, nil)
	st, err := s.Status(t.Context(), ch)
	if err != nil || !st.Online || !st.Paired || st.Heartbeat != 420 || cfg.HeartbeatSeconds != 420 || cfg.Window != window {
		t.Fatalf("negotiation status=%+v err=%v", st, err)
	}
	// 半开连接不能延长整个进程的停机等待。
	half, err := net.Dial("tcp", cred.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer half.Close()
	before := time.Now()
	stop()
	if time.Since(before) > 3*time.Second {
		t.Fatal("shutdown blocked on unauthenticated socket")
	}
	receive(t, second, wire.Disconnect, &reason)
	if reason.Reason != "shutdown" {
		t.Fatalf("unexpected reason %q", reason.Reason)
	}
}

func claim(t *testing.T, db *storage.Database, channel string, count int) []queue.Completion {
	t.Helper()
	now := time.Now()
	items, err := (storage.QueueStore{DB: db}).ClaimDue(t.Context(), channel, "test", count, now, now.Add(time.Minute))
	if err != nil || len(items) != count {
		t.Fatalf("claim=%d want=%d err=%v", len(items), count, err)
	}
	done := make([]queue.Completion, len(items))
	for i, item := range items {
		done[i] = queue.Completion{DeliveryID: item.ID, ChannelID: channel, Kind: item.Kind, LeaseToken: item.LeaseToken, Outcome: "success", FinishedAt: time.Now()}
	}
	return done
}

func status(t *testing.T, db *storage.Database, id, want string) {
	t.Helper()
	d, err := (storage.QueueStore{DB: db}).Get(t.Context(), id)
	if err != nil || d.DeviceStatus != want {
		t.Fatalf("device status=%q want=%q err=%v", d.DeviceStatus, want, err)
	}
}

func TestInboxWindowAndReceiptIsolation(t *testing.T) {
	db, keys := fixture(t, 2)
	s, _ := startServer(t, db, keys)
	slow, salt := invite(t, s, "ch-0")
	connect(t, slow, salt).Close()
	fast, salt := invite(t, s, "ch-1")
	b := connect(t, fast, salt)
	defer b.Close()
	receive(t, b, wire.SyncEnd, nil)
	prepareLoad(t, db)
	var targets []string
	for range window + 2 {
		targets = append(targets, "ch-0")
	}
	loadBatch(t, db, append(targets, "ch-1"))
	store := storage.QueueStore{DB: db}
	if err := store.CompleteBatch(t.Context(), claim(t, db, "ch-0", window+2)); err != nil {
		t.Fatal(err)
	}
	a := connect(t, slow, nil)
	defer a.Close()
	var ids []string
	var last uint64
	for range window {
		var msg pb.Push
		receive(t, a, wire.Push, &msg)
		if msg.Sequence <= last || msg.Title != "监控" || msg.ExpiresAt-msg.EnqueuedAt != 7*86400000 {
			t.Fatalf("bad push %v", &msg)
		}
		last = msg.Sequence
		ids = append(ids, msg.DeliveryId)
	}
	// 窗口已满时仍处理控制帧，且不能提前发送第 33 条。
	send(t, a, wire.Ping, nil)
	receive(t, a, wire.Pong, nil)
	if err := store.CompleteBatch(t.Context(), claim(t, db, "ch-1", 1)); err != nil {
		t.Fatal(err)
	}
	s.Wake("ch-1")
	var other pb.Push
	receive(t, b, wire.Push, &other)
	send(t, b, wire.Ack, &pb.Receipt{DeliveryIds: []string{other.DeliveryId, ids[0]}})
	var e pb.Error
	receive(t, b, wire.Error, &e)
	if e.Code != "INVALID_RECEIPT" {
		t.Fatalf("wrong error: %s", e.Code)
	}
	status(t, db, other.DeliveryId, "enqueued")
	status(t, db, ids[0], "enqueued")
	b2 := connect(t, fast, nil)
	defer b2.Close()
	receive(t, b2, wire.Push, &other)
	receive(t, b2, wire.SyncEnd, nil)
	one := &pb.Receipt{DeliveryIds: []string{other.DeliveryId}}
	send(t, b2, wire.Ack, one)
	receiptOK(t, b2, b2.Out.Seq)
	status(t, db, other.DeliveryId, "received")
	for _, typ := range []byte{wire.Ack, wire.Read, wire.Read, wire.Ack} {
		send(t, b2, typ, one)
	}
	for i := range uint64(4) {
		receiptOK(t, b2, b2.Out.Seq-3+i)
	}
	status(t, db, other.DeliveryId, "read")

	send(t, a, wire.Ack, &pb.Receipt{DeliveryIds: ids})
	receiptOK(t, a, a.Out.Seq)
	for range 2 {
		var msg pb.Push
		receive(t, a, wire.Push, &msg)
		if msg.Sequence <= last {
			t.Fatal("out of order after window opened")
		}
		last = msg.Sequence
	}
	var end pb.SyncEnd
	receive(t, a, wire.SyncEnd, &end)
	st, err := s.Status(t.Context(), "ch-0")
	if err != nil || st.Pending != 2 || end.LastSequence != last {
		t.Fatalf("window state: %+v last=%d err=%v", st, last, err)
	}
}

func TestDisableResumeAndRebind(t *testing.T) {
	db, keys := fixture(t, 1)
	s, _ := startServer(t, db, keys)
	ctx, actor := t.Context(), channels.Actor{}
	admin := channels.NewService(storage.ChannelStore{DB: db}, builtin.MustRegistry(), keys, clock.System{}, ids.NewULIDGenerator())
	admin.SetOnStateChange(s.ChannelChanged)
	const ch = "ch-0"
	if err := admin.Enable(ctx, ch, actor); !errors.Is(err, channels.ErrUnpaired) {
		t.Fatalf("enable without device: %v", err)
	}
	old, salt := invite(t, s, ch)
	connect(t, old, salt).Close()
	prepareLoad(t, db)
	loadBatch(t, db, []string{ch, ch, ch})
	items := claim(t, db, ch, 3)
	store := storage.QueueStore{DB: db}
	if err := store.CompleteBatch(ctx, items[:2]); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Disable(ctx, ch, "retain", actor); err != nil {
		t.Fatal(err)
	}
	c := connect(t, old, nil)
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	if err := enqueue(db, ch); err != nil {
		t.Fatal(err)
	}
	if err := store.CompleteBatch(ctx, claim(t, db, ch, 1)); err != nil {
		t.Fatal(err)
	}
	s.Wake(ch)
	var p pb.Push
	receive(t, c, wire.Push, &p)
	send(t, c, wire.Read, &pb.Receipt{DeliveryIds: []string{p.DeliveryId}})
	receiptOK(t, c, c.Out.Seq)
	status(t, db, p.DeliveryId, "read")
	if err := admin.Enable(ctx, ch, actor); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		receive(t, c, wire.Push, nil)
	}
	receive(t, c, wire.SyncEnd, nil)
	if err := admin.RevokeDevice(ctx, ch, actor); err != nil {
		t.Fatal(err)
	}
	receive(t, c, wire.Disconnect, nil)
	rejected(t, old, nil)
	if err := admin.Enable(ctx, ch, actor); !errors.Is(err, channels.ErrUnpaired) {
		t.Fatalf("enable after revoke: %v", err)
	}
	replacement, salt := invite(t, s, ch)
	next := connect(t, replacement, salt)
	defer next.Close()
	receive(t, next, wire.SyncEnd, nil)
	// 旧租约在重新绑定后才完成，原目标必须保持隔离。
	if err := store.CompleteBatch(ctx, items[2:]); err != nil {
		t.Fatal(err)
	}
	for _, item := range items {
		status(t, db, item.DeliveryID, "cancelled")
	}
	if err := admin.Enable(ctx, ch, actor); err != nil {
		t.Fatal(err)
	}
	receive(t, next, wire.SyncEnd, nil)

	// 在新设备上同时留下未确认的普通消息和测试消息。停用并取消待发时必须保留测试消息。
	loadBatch(t, db, []string{ch})
	if err := enqueue(db, ch); err != nil {
		t.Fatal(err)
	}
	remaining := claim(t, db, ch, 2)
	if err := store.CompleteBatch(ctx, remaining); err != nil {
		t.Fatal(err)
	}
	if _, err := admin.Disable(ctx, ch, "cancel", actor); err != nil {
		t.Fatal(err)
	}
	for _, item := range remaining {
		want := "cancelled"
		if item.Kind == "test" {
			want = "enqueued"
		}
		status(t, db, item.DeliveryID, want)
	}
}

func TestRetentionRespectsInboxExpiry(t *testing.T) {
	db, keys := fixture(t, 1)
	s, _ := startServer(t, db, keys)
	cred, salt := invite(t, s, "ch-0")
	connect(t, cred, salt).Close()
	if err := enqueue(db, "ch-0"); err != nil {
		t.Fatal(err)
	}
	items := claim(t, db, "ch-0", 1)
	if err := (storage.QueueStore{DB: db}).CompleteBatch(t.Context(), items); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Write.Exec("UPDATE messages SET updated_at_ms=1"); err != nil {
		t.Fatal(err)
	}
	clean := maintenance.New(db, "", clock.System{}, func(context.Context) (management.Settings, error) {
		return management.Settings{CompletedDays: 1, DeadDays: 1, AuditDays: 1}, nil
	}, nil, nil, nil, slog.Default())
	if n, err := clean.RunRetentionOnce(t.Context()); err != nil || n != 0 {
		t.Fatalf("removed pending inbox: %d %v", n, err)
	}
	if _, err := db.Write.Exec("UPDATE push_inbox SET expires_ms=1"); err != nil {
		t.Fatal(err)
	}
	status(t, db, items[0].DeliveryID, "expired")
	c := connect(t, cred, nil)
	defer c.Close()
	receive(t, c, wire.SyncEnd, nil)
	if n, err := clean.RunRetentionOnce(t.Context()); err != nil || n != 1 {
		t.Fatalf("retained expired inbox: %d %v", n, err)
	}
}

// 子进程在触发器执行后或回执写入后直接退出，不运行回滚和 Close，验证连接意外断开时未提交的写入会回滚。
func TestCrashRecovery(t *testing.T) {
	if dir := os.Getenv("NRP_TEST_CRASH_DB"); dir != "" {
		opts := config.Database{Driver: config.SQLite}
		if u := os.Getenv("NRP_TEST_CRASH_URL"); u != "" {
			opts = config.Database{Driver: config.Postgres, URL: u, MaxOpen: 1, MaxIdle: 1}
		}
		db, err := storage.ConnectWith(t.Context(), dir, opts)
		if err != nil {
			t.Fatal(err)
		}
		tx, err := db.Write.Begin()
		if err != nil {
			t.Fatal(err)
		}
		query := "UPDATE deliveries SET status='succeeded',completed_at_ms=1 WHERE status='processing'"
		if os.Getenv("NRP_TEST_STAGE") == "ack" {
			query = "UPDATE push_inbox SET ack_ms=1"
		}
		result, err := tx.Exec(query)
		if err != nil {
			t.Fatal(err)
		}
		if n, _ := result.RowsAffected(); n != 1 {
			t.Fatal("fault injection missed row")
		}
		os.Exit(73)
	}
	db, keys := fixture(t, 1)
	s, stop := startServer(t, db, keys)
	cred, salt := invite(t, s, "ch-0")
	connect(t, cred, salt).Close()
	stop()
	if err := enqueue(db, "ch-0"); err != nil {
		t.Fatal(err)
	}
	item := claim(t, db, "ch-0", 1)[0]
	crash := func(stage string) {
		t.Helper()
		dir := db.DataDir
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestCrashRecovery$")
		cmd.Env = append(os.Environ(), "NRP_TEST_CRASH_DB="+dir, "NRP_TEST_STAGE="+stage, "NRP_TEST_CRASH_URL="+db.Options.URL)
		out, err := cmd.CombinedOutput()
		var exit *exec.ExitError
		if !errors.As(err, &exit) || exit.ExitCode() != 73 {
			t.Fatalf("child: %v %s", err, out)
		}
		db, err = storage.OpenWith(t.Context(), dir, db.Options)
		if err != nil {
			t.Fatal(err)
		}
		reopened := db
		t.Cleanup(func() { reopened.Close() })
	}
	crash("inbox")
	status(t, db, item.DeliveryID, "")
	store := storage.QueueStore{DB: db}
	stale := item
	stale.LeaseToken = "stale"
	if ok, err := store.Complete(t.Context(), stale); err != nil || ok {
		t.Fatalf("stale complete: %v %v", ok, err)
	}
	if ok, err := store.Complete(t.Context(), item); err != nil || !ok {
		t.Fatalf("complete: %v %v", ok, err)
	}
	status(t, db, item.DeliveryID, "enqueued")
	s, stop = startServer(t, db, keys)
	cred.Address = s.cfg.PublicAddr
	c := connect(t, cred, nil)
	var original pb.Push
	receive(t, c, wire.Push, &original)
	c.Close()
	stop()
	crash("ack")
	status(t, db, item.DeliveryID, "enqueued")
	s, _ = startServer(t, db, keys)
	cred.Address = s.cfg.PublicAddr
	c = connect(t, cred, nil)
	defer c.Close()
	var replay pb.Push
	receive(t, c, wire.Push, &replay)
	receive(t, c, wire.SyncEnd, nil)
	if !proto.Equal(&original, &replay) || replay.DeliveryId != item.DeliveryID {
		t.Fatal("delivery identity changed after restart")
	}
	send(t, c, wire.Ack, &pb.Receipt{DeliveryIds: []string{item.DeliveryID}})
	receiptOK(t, c, c.Out.Seq)
	c.Close()
	final := connect(t, cred, nil)
	defer final.Close()
	receive(t, final, wire.SyncEnd, nil)
	status(t, db, item.DeliveryID, "received")
}
