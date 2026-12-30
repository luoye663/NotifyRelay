package queue_test

import (
	"bufio"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/queue"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

// 仅代理本机测试库。在每个 ReadyForQuery 响应上加一次延迟，
// 让流水线中的多条 SQL 只付一次往返成本，不按 TCP 分包或 SQL 数量计时。
type latencyProbe struct {
	rtt        time.Duration
	mu         sync.Mutex
	rounds     []int
	dropCommit atomic.Bool
}

func delayPostgres(b testing.TB, opts *config.Database, rtt time.Duration) *latencyProbe {
	u, err := url.Parse(opts.URL)
	if err != nil || u.Query().Get("sslmode") != "disable" {
		b.Skip("requires a local PostgreSQL test instance without TLS")
	}
	q := u.Query()
	port := q.Get("port")
	if port == "" {
		port = u.Port()
		q.Set("port", port)
	}
	socket := ".s.PGSQL." + port
	network, target := "unix", filepath.Join(q.Get("host"), socket)
	if !filepath.IsAbs(q.Get("host")) {
		// CI 使用容器映射到环回地址。客户端始终经私有 Unix 套接字接入代理。
		if !net.ParseIP(u.Hostname()).IsLoopback() {
			b.Skip("requires a Unix socket or loopback address")
		}
		network, target = "tcp", net.JoinHostPort(u.Hostname(), port)
		u.Host = ""
	}
	dir, err := os.MkdirTemp("", "nr-rtt-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { os.Remove(dir) })
	l, err := net.Listen("unix", filepath.Join(dir, socket))
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { l.Close() })
	q.Set("host", dir)
	u.RawQuery, opts.MaintenanceURL = q.Encode(), opts.AdminURL()
	opts.URL = u.String()
	w := &latencyProbe{rtt: rtt}
	go func() {
		for {
			client, err := l.Accept()
			if err != nil {
				return
			}
			go w.relay(client, network, target)
		}
	}()
	return w
}

func (w *latencyProbe) relay(client net.Conn, network, target string) {
	defer client.Close()
	db, err := net.Dial(network, target)
	if err != nil {
		return
	}
	defer db.Close()
	go func() {
		io.Copy(db, client)
		db.Close()
	}()
	in, out := bufio.NewReader(db), bufio.NewWriter(client)
	rounds := 0
	for {
		header, err := in.Peek(5)
		if err != nil {
			return
		}
		kind := header[0]
		size := int64(binary.BigEndian.Uint32(header[1:])) + 1
		// 在服务端已经提交、客户端尚未收到成功响应时断开连接。
		if kind == 'C' && size == 12 && w.dropCommit.Load() {
			msg, err := in.Peek(12)
			if err != nil {
				return
			}
			if string(msg[5:]) == "COMMIT\x00" && w.dropCommit.Swap(false) {
				return
			}
		}
		if kind == 'Z' {
			msg, err := in.Peek(6)
			if err != nil {
				return
			}
			// 按连接区分显式事务，排除并行租约检查等事务外的查询。
			if msg[5] == 'T' {
				rounds++
			} else if rounds > 0 {
				w.mu.Lock()
				w.rounds = append(w.rounds, rounds+1)
				w.mu.Unlock()
				rounds = 0
			}
			time.Sleep(w.rtt)
		}
		if _, err := io.CopyN(out, in, size); err != nil {
			return
		}
		if kind == 'Z' || kind == 'R' || kind == 'E' {
			if out.Flush() != nil {
				return
			}
		}
	}
}

func (w *latencyProbe) median() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.rounds) == 0 {
		return 0
	}
	slices.Sort(w.rounds)
	return w.rounds[len(w.rounds)/2]
}

func openPostgresProbe(t *testing.T) (*storage.Database, *latencyProbe) {
	t.Helper()
	opts := testdb.Options(t)
	if opts.Driver != config.Postgres {
		t.Skip("requires PostgreSQL")
	}
	wire := delayPostgres(t, &opts, 0)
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
	wire.dropCommit.Store(true)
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
	wire.dropCommit.Store(true)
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
