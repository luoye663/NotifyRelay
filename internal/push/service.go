// Package push serves native device connections and delivers committed inbox entries.
package push

import (
	"context"
	"crypto/tls"
	"errors"
	"log/slog"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"

	"github.com/luoye663/NotifyRelay/internal/secrets"
	storage "github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

type Options struct {
	Enabled          bool
	Bind, PublicAddr string
	MaxConnections   int
}

type Service struct {
	listener    listenerState
	certificate atomic.Pointer[tls.Certificate]
	handshakes  prometheus.Histogram
	configMu    sync.RWMutex
	cfg         Options
	db          *storage.Database
	secrets     *secrets.Manager
	log         *slog.Logger
	gate        sync.RWMutex // 会话更换与回执提交互斥，不在此锁内做网络 I/O。
	mu          sync.RWMutex
	live        map[string]*session
	pending     chan receipt
	counts      *prometheus.CounterVec
	latency     prometheus.Histogram
	onReceipts  func(time.Time)
}

func New(db *storage.Database, keys *secrets.Manager, cfg Options, reg *prometheus.Registry, log *slog.Logger) *Service {
	s := &Service{cfg: cfg, db: db, secrets: keys, log: log, live: make(map[string]*session),
		handshakes: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "notifyrelay_push_tls_handshake_seconds", Help: "Push TLS handshake duration, including rejected handshakes."}),
		counts:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_push_events_total", Help: "Native push events by bounded type."}, []string{"event"}),
		latency:    prometheus.NewHistogram(prometheus.HistogramOpts{Name: "notifyrelay_push_ack_seconds", Help: "Time from inbox enqueue to first committed acknowledgement."})}
	reg.MustRegister(s.handshakes, s.counts, s.latency, prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_push_online", Help: "Authenticated device sessions."}, func() float64 { s.mu.RLock(); defer s.mu.RUnlock(); return float64(len(s.live)) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_push_pending", Help: "Unacknowledged nonexpired inbox entries."}, func() float64 {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			var n int
			if s.db.Read.QueryRowContext(ctx, "SELECT count(*) FROM push_inbox WHERE cancelled=0 AND ack_ms IS NULL AND expires_ms>?", time.Now().UnixMilli()).Scan(&n) != nil {
				return -1
			}
			return float64(n)
		}))
	return s
}

// SetOnReceipts 在启动前注册。每批实际改变状态的回执只发一次控制台刷新事件。
func (s *Service) SetOnReceipts(fn func(time.Time)) { s.onReceipts = fn }

func (s *Service) find(channel string) *session {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.live[channel]
}

func (s *Service) Wake(channel string) {
	if c := s.find(channel); c != nil {
		c.notify()
	}
}

func (s *Service) drop(channel, reason string) {
	s.mu.Lock()
	c := s.live[channel]
	delete(s.live, channel)
	s.mu.Unlock()
	if c != nil {
		c.stop(reason)
	}
}

type limiter struct {
	start time.Time
	count int
}

func (l *limiter) allow(now time.Time, n int) bool {
	if now.Sub(l.start) >= time.Second {
		l.start = now
		l.count = 0
	}
	l.count++
	return l.count <= n
}

func (s *Service) Serve(ctx context.Context, ln net.Listener) error {
	// 每轮监听独享回执队列，旧队列会在所有连接退出后关闭并排空。
	if s.certificate.Load() == nil {
		ln.Close()
		return ErrIdentity
	}
	tlsConfig := s.serverTLS()
	s.pending = make(chan receipt, 1024)
	ctx, cancel := context.WithCancel(ctx)
	var clients sync.WaitGroup
	clients.Go(func() { s.maintainCertificate(ctx, ln.Close) })
	done := make(chan struct{})
	// 正常停机给已收回执独立的提交时间，磁盘故障时也限制整个队列的等待时间。
	flushCtx, stopFlush := context.WithCancel(context.Background())
	defer stopFlush()
	go func() { defer close(done); s.batchReceipts(flushCtx) }()
	active := make(chan struct{}, s.cfg.MaxConnections)
	handshakes := make(chan struct{}, min(256, s.cfg.MaxConnections))
	// 限速表每秒释放，拒绝连接不分配会话队列。
	ips := map[string]int{}
	var reset time.Time
	stopAccept := context.AfterFunc(ctx, func() { ln.Close() })
	defer func() {
		stopAccept()
		cancel()
		timer := time.AfterFunc(5*time.Second, stopFlush)
		defer timer.Stop()
		ln.Close()
		clients.Wait()
		close(s.pending)
		<-done
	}()
	var retry time.Duration
	for {
		conn, err := ln.Accept()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			// 临时资源耗尽时保留已认证会话，避免空转或拖垮同进程的 HTTP 服务。
			var transient net.Error
			if !errors.As(err, &transient) || !transient.Temporary() {
				return err
			}
			retry = min(time.Second, max(5*time.Millisecond, 2*retry))
			s.counts.WithLabelValues("accept_retry").Inc()
			select {
			case <-ctx.Done():
				return nil
			case <-time.After(retry):
				continue
			}
		}
		retry = 0
		now := time.Now()
		if now.After(reset) {
			clear(ips)
			reset = now.Add(time.Second)
		}
		host, _, _ := net.SplitHostPort(conn.RemoteAddr().String())
		if len(active) >= cap(active) || len(handshakes) >= cap(handshakes) || ips[host] >= 64 {
			conn.Close()
			s.counts.WithLabelValues("limited").Inc()
			continue
		}
		ips[host]++
		active <- struct{}{}
		handshakes <- struct{}{}
		clients.Add(1)
		go func() {
			defer clients.Done()
			defer func() { <-active }()
			defer conn.Close()
			if tcp, ok := conn.(*net.TCPConn); ok {
				if err := tcp.SetKeepAlive(false); err != nil {
					s.counts.WithLabelValues("keepalive_error").Inc()
				}
			}
			// 未认证连接未注册到 live，停机时也要打断阻塞中的握手。
			interrupt := context.AfterFunc(ctx, func() { conn.Close() })
			c, err := s.login(ctx, tls.Server(conn, tlsConfig))
			interrupt()
			<-handshakes
			if err != nil {
				if !errors.Is(err, errTLSHandshake) {
					s.counts.WithLabelValues("auth_failed").Inc()
				}
				return
			}
			defer func() {
				s.mu.Lock()
				if s.live[c.channel] == c {
					delete(s.live, c.channel)
				}
				s.mu.Unlock()
			}()
			if err := c.run(ctx); err != nil && !errors.Is(err, net.ErrClosed) {
				s.counts.WithLabelValues("connection_error").Inc()
			}
		}()
	}
}

// 切换启用状态后重扫未确认项，避免禁用时发出的测试消息跨过保留的旧投递。
func (s *Service) ChannelChanged(channel, reason string) {
	if reason == "enabled" {
		if c := s.find(channel); c != nil {
			c.rescan.Store(true)
			c.notify()
		}
		return
	}
	s.gate.Lock()
	defer s.gate.Unlock()
	s.drop(channel, reason)
}
