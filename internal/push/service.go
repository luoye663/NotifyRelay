// Package push serves native device connections and delivers committed inbox entries.
package push

import (
	"context"
	"crypto/tls"
	"log/slog"
	"net"
	"net/netip"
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
	WSBind           string
	TrustedProxies   []netip.Prefix
	MaxConnections   int
}

type Service struct {
	master      bool
	forward     func(context.Context, net.Conn, string, string)
	renew       func() error
	events      recentEvents
	listener    listenerState
	certificate atomic.Pointer[tls.Certificate]
	handshakes  prometheus.Histogram
	configMu    sync.RWMutex
	cfg         Options
	routes      Routes
	lines       map[string]lineStats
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
	activity    chan activity
	onDevices   func(time.Time)
}

func New(db *storage.Database, keys *secrets.Manager, cfg Options, reg *prometheus.Registry, log *slog.Logger) *Service {
	if cfg.WSBind == "" {
		cfg.WSBind = "127.0.0.1:26550"
	}
	s := &Service{cfg: cfg, routes: Routes{Mode: "tcp", Address: cfg.PublicAddr, InnerTLS: true, MaxHeartbeat: 60}, lines: make(map[string]lineStats), db: db, secrets: keys, log: log, live: make(map[string]*session),
		handshakes: prometheus.NewHistogram(prometheus.HistogramOpts{Name: "notifyrelay_push_tls_handshake_seconds", Help: "Push TLS handshake duration, including rejected handshakes."}),
		counts:     prometheus.NewCounterVec(prometheus.CounterOpts{Name: "notifyrelay_push_events_total", Help: "Native push events by bounded type."}, []string{"event"}),
		latency:    prometheus.NewHistogram(prometheus.HistogramOpts{Name: "notifyrelay_push_ack_seconds", Help: "Time from inbox enqueue to first committed acknowledgement."})}
	reg.MustRegister(s.handshakes, s.counts, s.latency, prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_push_online", Help: "Authenticated device sessions."}, func() float64 { s.mu.RLock(); defer s.mu.RUnlock(); return float64(len(s.live)) }),
		prometheus.NewGaugeFunc(prometheus.GaugeOpts{Name: "notifyrelay_push_pending", Help: "Unacknowledged nonexpired inbox entries."}, func() float64 {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if s.db == nil {
				return 0
			}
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
	if reason == "revoke" {
		delete(s.lines, channel)
	}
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
