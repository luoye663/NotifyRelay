package testdb

import (
	"bufio"
	"encoding/binary"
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
)

// 仅代理本机测试库。在每个 ReadyForQuery 响应上加一次延迟，
// 让流水线中的多条 SQL 只付一次往返成本，不按 TCP 分包或 SQL 数量计时。
type LatencyProbe struct {
	rtt         time.Duration
	mu          sync.Mutex
	rounds      []int
	dropCommit  atomic.Bool
	roundsTotal atomic.Int64
}

func DelayPostgres(b testing.TB, opts *config.Database, rtt time.Duration) *LatencyProbe {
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
	w := &LatencyProbe{rtt: rtt}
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

func (w *LatencyProbe) relay(client net.Conn, network, target string) {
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
			w.roundsTotal.Add(1)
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

func (w *LatencyProbe) Median() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.rounds) == 0 {
		return 0
	}
	slices.Sort(w.rounds)
	return w.rounds[len(w.rounds)/2]
}

func (w *LatencyProbe) Total() int64 { return w.roundsTotal.Load() }
func (w *LatencyProbe) DropCommit()  { w.dropCommit.Store(true) }
