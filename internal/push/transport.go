package push

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"regexp"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

// 两个监听器共享连接、未认证握手和来源速率限额，以及唯一回执队列。
type pushRun struct {
	ctx                            context.Context
	sessions                       sync.WaitGroup
	s                              *Service
	tls                            *tls.Config
	active, handshakes             chan struct{}
	mu                             sync.Mutex
	ips                            map[string]int
	reset                          time.Time
	cancel, stopFlush              context.CancelFunc
	done, maintained, activityDone chan struct{}
}

func (s *Service) startRun() *pushRun {
	ctx, cancel := context.WithCancel(context.Background())
	flush, stopFlush := context.WithCancel(context.Background())
	r := &pushRun{ctx: ctx, s: s, tls: s.serverTLS(), active: make(chan struct{}, s.cfg.MaxConnections), handshakes: make(chan struct{}, min(256, s.cfg.MaxConnections)), ips: map[string]int{}, cancel: cancel, stopFlush: stopFlush, done: make(chan struct{}), maintained: make(chan struct{})}
	// 只有持有设备数据库的进程写入活动和回执，Agent 只需维护监听器和 TLS 身份。
	if s.forward == nil {
		s.pending = make(chan receipt, 1024)
		s.activity = make(chan activity, 2048)
		r.activityDone = make(chan struct{})
		go func() { defer close(r.activityDone); s.batchActivity(flush) }()
		go func() { defer close(r.done); s.batchReceipts(flush) }()
	}
	go func() {
		defer close(r.maintained)
		if s.master {
			return
		}
		if s.forward != nil {
			ticker := time.NewTicker(24 * time.Hour)
			defer ticker.Stop()
			for {
				select {
				case <-ctx.Done():
					return
				case <-ticker.C:
					if s.renew() != nil {
						go r.fail(nil, ErrIdentity)
						return
					}
				}
			}
		}
		s.maintainCertificate(ctx, func() error { go r.fail(nil, ErrIdentity); return nil })
	}()
	return r
}

func (r *pushRun) finish() {
	r.cancel()
	r.sessions.Wait()
	<-r.maintained
	defer r.stopFlush()
	if r.s.forward != nil {
		return
	}
	close(r.s.pending)
	close(r.s.activity)
	<-r.activityDone
	<-r.done
}

func (r *pushRun) fail(e *endpoint, err error) {
	s := r.s
	st := &s.listener
	st.mu.Lock()
	defer st.mu.Unlock()
	if st.run == r && (e == nil || st.tcp == e || st.ws == e) {
		s.log.Error("push listener stopped", "error", err)
		s.stopLocked()
	}
}

type endpoint struct {
	net.Listener
	*pushRun
	ctx     context.Context
	cancel  context.CancelFunc
	done    chan struct{}
	clients sync.WaitGroup
}

func (r *pushRun) start(ln net.Listener, ws bool) *endpoint {
	ctx, cancel := context.WithCancel(context.Background())
	e := &endpoint{Listener: ln, pushRun: r, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	r.s.log.Info("NRP/2 listener started", "websocket", ws, "bind", ln.Addr().String())
	go func() {
		var err error
		if ws {
			err = e.serveWS()
		} else {
			err = e.serveTCP()
		}
		close(e.done)
		if ctx.Err() == nil {
			r.fail(e, err)
		}
	}()
	return e
}

func (e *endpoint) stop() {
	if e == nil {
		return
	}
	e.cancel()
	e.Listener.Close()
	<-e.done
	e.clients.Wait()
}

type slot struct {
	net.Conn
	e                  *endpoint
	handshake, release sync.Once
}

func (c *slot) authenticated() { c.handshake.Do(func() { <-c.e.handshakes }) }
func (c *slot) finish()        { c.release.Do(func() { c.authenticated(); <-c.e.active; c.e.clients.Done() }) }

func (e *endpoint) Accept() (net.Conn, error) {
	for {
		c, err := e.Listener.Accept()
		if err != nil {
			return nil, err
		}
		if !e.reserve() {
			c.Close()
			e.s.counts.WithLabelValues("limited").Inc()
			continue
		}
		if tcp, ok := c.(*net.TCPConn); ok && tcp.SetKeepAlive(false) != nil {
			e.s.counts.WithLabelValues("keepalive_error").Inc()
		}
		e.clients.Add(1)
		return &slot{Conn: c, e: e}, nil
	}
}

func (r *pushRun) reserve() bool {
	select {
	case r.active <- struct{}{}:
	default:
		return false
	}
	select {
	case r.handshakes <- struct{}{}:
		return true
	default:
		<-r.active
		return false
	}
}

func (r *pushRun) allow(addr string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	now := time.Now()
	if !now.Before(r.reset) {
		clear(r.ips)
		r.reset = now.Add(time.Second)
	}
	if r.ips[addr] >= 64 {
		r.s.counts.WithLabelValues("limited").Inc()
		return false
	}
	r.ips[addr]++
	return true
}

func (e *endpoint) serveTCP() error {
	var retry time.Duration
	for {
		conn, err := e.Accept()
		if err != nil {
			var transient net.Error
			if !errors.As(err, &transient) || !transient.Temporary() {
				return err
			}
			retry = min(time.Second, max(5*time.Millisecond, 2*retry))
			e.s.counts.WithLabelValues("accept_retry").Inc()
			select {
			case <-e.ctx.Done():
				return nil
			case <-time.After(retry):
				continue
			}
		}
		retry = 0
		raw := conn.(*slot)
		host, _, _ := net.SplitHostPort(raw.RemoteAddr().String())
		if !e.allow(host) {
			raw.Close()
			raw.finish()
			continue
		}
		go func() {
			defer raw.finish()
			defer raw.Close()
			e.handle(raw, raw, "tcp", true, 1200)
		}()
	}
}

type connKey struct{}

func (e *endpoint) serveWS() error {
	// HTTP 头读取也占用握手名额。升级之后 HTTP Server 不再跟踪该连接，由会话负责排空。
	srv := &http.Server{Handler: http.HandlerFunc(e.upgrade), ReadHeaderTimeout: 5 * time.Second, WriteTimeout: 5 * time.Second, MaxHeaderBytes: 8192,
		ConnContext: func(ctx context.Context, c net.Conn) context.Context {
			return context.WithValue(ctx, connKey{}, c.(*slot))
		},
		ConnState: func(c net.Conn, state http.ConnState) {
			if state == http.StateClosed {
				c.(*slot).finish()
			}
		},
	}
	srv.SetKeepAlivesEnabled(false)
	defer srv.Close()
	return srv.Serve(e)
}

func (s *Service) source(r *http.Request) string {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	peer, err := netip.ParseAddr(host)
	if err != nil {
		return host
	}
	for _, p := range s.cfg.TrustedProxies {
		if p.Contains(peer.Unmap()) {
			// 仅接受最后一跳明确覆盖的单个地址，拒绝使用客户端拼接的转发链。
			ips := r.Header.Values("X-Forwarded-For")
			if len(ips) == 1 {
				if ip, err := netip.ParseAddr(ips[0]); err == nil && ip.Zone() == "" {
					return ip.Unmap().String()
				}
			}
			break
		}
	}
	return peer.Unmap().String()
}

// 扩展的来源与节点域名不同，Firefox 还会为每次安装生成独立 UUID。
// 仅为这两种完整来源增加例外。设备身份始终由后续 NRP/2 握手确认。
var extensionOrigin = regexp.MustCompile(`^(chrome-extension://[a-p]{32}|moz-extension://[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12})$`)

func (e *endpoint) upgrade(w http.ResponseWriter, req *http.Request) {
	if req.Method != "GET" || req.RequestURI != wire.WSPath || req.ContentLength != 0 || len(req.TransferEncoding) != 0 {
		http.NotFound(w, req)
		return
	}
	if !e.allow(e.s.source(req)) {
		http.Error(w, "busy", http.StatusTooManyRequests)
		return
	}
	e.s.configMu.RLock()
	route := e.s.routes
	e.s.configMu.RUnlock()
	protocol := wire.Subprotocol(route.InnerTLS)
	if !route.WS() || len(req.Header.Values("Sec-WebSocket-Protocol")) != 1 || req.Header.Get("Sec-WebSocket-Protocol") != protocol {
		e.s.counts.WithLabelValues("wss_policy_mismatch").Inc()
		http.Error(w, "transport policy mismatch", http.StatusConflict)
		return
	}
	raw := req.Context().Value(connKey{}).(*slot)
	opts := &websocket.AcceptOptions{Subprotocols: []string{protocol}, CompressionMode: websocket.CompressionDisabled}
	if origins := req.Header.Values("Origin"); len(origins) > 1 {
		http.Error(w, "invalid origin", http.StatusForbidden)
		return
	} else if len(origins) == 1 && extensionOrigin.MatchString(origins[0]) {
		opts.OriginPatterns = []string{origins[0]}
	}
	ws, err := websocket.Accept(w, req, opts)
	if err != nil {
		return
	}
	defer raw.finish()
	defer ws.CloseNow()
	e.handle(raw, wire.WebSocketStream(ws), "wss", route.InnerTLS, uint32(route.MaxHeartbeat))
}

func (e *endpoint) handle(raw *slot, conn net.Conn, transport string, inner bool, maximum uint32) {
	s := e.s
	interrupt := context.AfterFunc(e.ctx, func() { raw.Close() })
	if inner {
		conn = tls.Server(conn, e.tls)
	}
	if s.forward != nil {
		defer interrupt()
		secure, ok := conn.(*tls.Conn)
		if !ok {
			if transport == "wss" && !inner {
				raw.authenticated()
				s.forward(e.ctx, conn, transport, "")
			}
			return
		}
		ctx, stop := context.WithTimeout(e.ctx, handshakeTimeout)
		err := secure.HandshakeContext(ctx)
		stop()
		raw.authenticated()
		if err == nil {
			s.forward(e.ctx, secure, transport, tls.VersionName(secure.ConnectionState().Version))
		}
		return
	}
	c, err := s.login(e.ctx, conn, transport, inner, maximum)
	interrupt()
	raw.authenticated()
	if err != nil {
		if !errors.Is(err, errTLSHandshake) {
			s.counts.WithLabelValues("auth_failed").Inc()
		}
		return
	}
	s.runSession(e.ctx, c)
}
func (s *Service) runSession(ctx context.Context, c *session) {
	defer func() {
		s.mu.Lock()
		if s.live[c.channel] == c {
			delete(s.live, c.channel)
		}
		s.mu.Unlock()
	}()
	err := c.run(ctx)
	if c.event.Result == "connected" {
		ev := c.event
		ev.Stage = "link"
		ev.Result = c.ended
		if ev.Result == "" {
			ev.Result = "closed"
			if err != nil {
				ev.Result = failureKind(err)
			}
		}
		ev.At = time.Now().UnixMilli()
		ev.Duration = ev.At - c.event.At
		s.events.add(ev)
		c.recordActivity(ev.At)
	}
	if err != nil && !errors.Is(err, net.ErrClosed) {
		s.counts.WithLabelValues("connection_error").Inc()
	}
}
