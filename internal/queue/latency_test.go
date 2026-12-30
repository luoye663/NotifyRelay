package queue_test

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
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
)

// 仅代理本机测试库的 Unix 套接字。在每个 ReadyForQuery 响应上加一次延迟，
// 让流水线中的多条 SQL 只付一次往返成本，不按 TCP 分包或 SQL 数量计时。
type latencyProbe struct {
	rtt    time.Duration
	mu     sync.Mutex
	rounds []int
}

func delayPostgres(b *testing.B, opts *config.Database, rtt time.Duration) *latencyProbe {
	u, err := url.Parse(opts.URL)
	if err != nil || !filepath.IsAbs(u.Query().Get("host")) || u.Query().Get("sslmode") != "disable" {
		b.Skip("requires a local PostgreSQL test instance over a Unix socket")
	}
	dir, err := os.MkdirTemp("", "nr-rtt-")
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(func() { os.Remove(dir) })
	q := u.Query()
	socket := ".s.PGSQL." + q.Get("port")
	target := filepath.Join(q.Get("host"), socket)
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
			go w.relay(client, target)
		}
	}()
	return w
}

func (w *latencyProbe) relay(client net.Conn, target string) {
	defer client.Close()
	db, err := net.Dial("unix", target)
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
