package push

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"sync/atomic"
	"time"

	"google.golang.org/protobuf/proto"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

const (
	window           = 32
	windowBytes      = 4 << 20
	handshakeTimeout = 10 * time.Second
	writeTimeout     = 10 * time.Second
	ackTimeout       = 90 * time.Second
)

type session struct {
	agentID                    string
	connected                  atomic.Int64
	event                      ConnectionEvent
	ended                      string
	service                    *Service
	tlsVersion                 string
	transport                  string
	innerTLS                   bool
	minHeartbeat, maxHeartbeat uint32
	conn                       net.Conn
	in, out                    wire.Stream
	channel, device            string
	auth                       pb.Auth
	heartbeat, last            atomic.Int64
	rescan                     atomic.Bool
	wake                       chan struct{}
	quit                       chan string
	cursor                     uint64
	outstanding                map[string]flight
	bytes                      int
	syncing                    bool
	blocked                    bool
	receipts                   chan receiptResult
	processing                 int
}

type flight struct {
	size  int
	until time.Time
}

func (c *session) notify() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *session) stop(reason string) {
	select {
	case c.quit <- reason:
	default:
	}
}

func (c *session) config() *pb.Config {
	return &pb.Config{HeartbeatSeconds: uint32(c.heartbeat.Load()), MinSeconds: c.minHeartbeat, MaxSeconds: c.maxHeartbeat, GraceSeconds: 60, TimeoutSeconds: 30, Window: window}
}

var errTLSHandshake = errors.New("TLS handshake failed")

func (s *Service) login(ctx context.Context, conn net.Conn, transport string, inner bool, maximum uint32) (result *session, failure error) {
	started := time.Now()
	event := ConnectionEvent{Transport: transport, Stage: "tls"}
	defer func() {
		if failure != nil {
			event.At = time.Now().UnixMilli()
			event.Duration = time.Since(started).Milliseconds()
			event.Result = failureKind(failure)
			// 标签仅由固定阶段和分类组成，不记录客户端输入、原始异常或密钥。
			s.counts.WithLabelValues("login_" + event.Stage + "_" + event.Result).Inc()
			s.events.add(event)
		}
	}()
	version := ""
	if secure, ok := conn.(*tls.Conn); ok {
		start := time.Now()
		tlsCtx, stop := context.WithTimeout(ctx, handshakeTimeout)
		err := secure.HandshakeContext(tlsCtx)
		stop()
		s.handshakes.Observe(time.Since(start).Seconds())
		if err != nil {
			s.counts.WithLabelValues("tls_failed").Inc()
			return nil, errors.Join(errTLSHandshake, err)
		}
		version = tls.VersionName(secure.ConnectionState().Version)
		s.counts.WithLabelValues("tls_success").Inc()
	}
	// 认证期限覆盖数据库激活和 AUTH_OK 写入，分阶段超时不随每一帧重置。
	started = time.Now()
	event.Stage = "hello"
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	deadline, _ := ctx.Deadline()
	if err := conn.SetDeadline(deadline); err != nil {
		return nil, err
	}
	minimum := uint32(60)
	if transport == "wss" {
		minimum = 30
	}
	c := &session{
		service: s, conn: conn, tlsVersion: version, transport: transport, innerTLS: inner, minHeartbeat: minimum, maxHeartbeat: maximum,
		wake: make(chan struct{}, 1), quit: make(chan string, 1),
		outstanding: make(map[string]flight), syncing: true, receipts: make(chan receiptResult, window),
	}
	f, err := c.in.Read(conn, wire.ControlMax)
	var h pb.Hello
	if err != nil {
		return nil, err
	}
	if f.Type != wire.Hello || proto.Unmarshal(f.Body, &h) != nil || len(h.ClientNonce) != 32 || len(h.DeviceId) != 26 {
		return nil, wire.ErrFrame
	}
	event.device = h.DeviceId
	event.Trace = wire.TraceID(h.ClientNonce)
	event.Stage = "credential"
	channel, key, err := s.credential(ctx, &h)
	if err != nil {
		return nil, err
	}
	c.device, c.channel = h.DeviceId, channel
	nonce := make([]byte, 32)
	rand.Read(nonce)
	challenge, err := proto.Marshal(&pb.Challenge{ServerNonce: nonce})
	if err != nil {
		return nil, err
	}
	event.Stage = "challenge"
	if err = c.out.WriteBytes(conn, wire.Challenge, challenge); err != nil {
		return nil, err
	}
	c.in.Key, c.out.Key = wire.Keys(key, f.Body, challenge)
	event.Stage = "auth"
	f, err = c.in.Read(conn, wire.ControlMax)
	if err != nil {
		return nil, err
	}
	if f.Type != wire.Auth || proto.Unmarshal(f.Body, &c.auth) != nil {
		return nil, wire.ErrFrame
	}
	event.Verified = true
	event.Stage = "activate"
	a := &c.auth
	if len(a.Name) > 128 || len(a.Os) > 64 || len(a.Version) > 64 || len(a.Network) > 32 {
		return nil, wire.ErrFrame
	}
	interval := a.HeartbeatSeconds
	if interval == 0 {
		interval = 180
		if a.Network == "wifi" {
			interval = 300
		}
	}
	c.heartbeat.Store(int64(min(max(interval, minimum), maximum)))
	c.last.Store(time.Now().UnixMilli())
	pair := len(h.PairingSalt) > 0
	s.gate.Lock()
	defer s.gate.Unlock()
	// 升级和认证之间可能切换策略，必须在消费配对码之前再次确认。
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	if !s.cfg.Enabled || (transport == "tcp" && !s.routes.TCP()) || (transport == "wss" && (!s.routes.WS() || (!s.master && inner != s.routes.InnerTLS) || maximum != uint32(s.routes.MaxHeartbeat))) {
		return nil, ErrState
	}
	if err = ctx.Err(); err != nil {
		return nil, err
	}
	if remote, ok := conn.(*agentConn); ok {
		if !remote.valid() || !s.allowed(ctx, channel, remote.group) {
			return nil, ErrState
		}
		c.agentID, c.tlsVersion = remote.id, remote.version
	}
	if err = s.activate(ctx, c, key, pair); err != nil {
		return nil, err
	}
	event.Stage = "auth_ok"
	event.At = started.UnixMilli()
	c.event = event
	s.mu.Lock()
	old := s.live[channel]
	s.live[channel] = c
	stats := s.lines[channel]
	if stats.device != c.device {
		stats = lineStats{device: c.device}
	}
	if stats.last != "" && stats.last != transport {
		stats.switches++
		s.counts.WithLabelValues("transport_switch").Inc()
	}
	stats.last = transport
	s.lines[channel] = stats
	s.counts.WithLabelValues("connected_" + transport).Inc()
	s.mu.Unlock()
	if old != nil {
		old.stop("replaced")
	}
	if pair {
		s.counts.WithLabelValues("paired").Inc()
	} else {
		s.counts.WithLabelValues("reconnected").Inc()
	}
	return c, nil
}

func (c *session) send(t byte, m proto.Message) error {
	if err := c.conn.SetWriteDeadline(time.Now().Add(writeTimeout)); err != nil {
		return err
	}
	if err := c.out.Write(c.conn, t, m); err != nil {
		return err
	}
	// 每帧独立计时。推送周期接近写超时时，WebSocket 适配器上一帧的
	// 定时回调可能在下一次写入期间才运行，误取消仍有充足时间的新帧。
	return c.conn.SetWriteDeadline(time.Time{})
}

// 每个会话只有 run 写 socket。读协程只解帧，限制首字节到整帧的等待时间。
func (c *session) read(ctx context.Context, frames chan<- wire.Frame) {
	defer close(frames)
	r := bufio.NewReader(c.conn)
	var limit limiter
	for {
		if err := c.conn.SetReadDeadline(time.Time{}); err != nil {
			return
		}
		if _, err := r.Peek(1); err != nil {
			return
		}
		if err := c.conn.SetReadDeadline(time.Now().Add(10 * time.Second)); err != nil {
			return
		}
		f, err := c.in.Read(r, wire.ControlMax)
		if err != nil || !limit.allow(time.Now(), 256) {
			return
		}
		select {
		case frames <- f:
		case <-ctx.Done():
			return
		}
	}
}

func (c *session) run(parent context.Context) error {
	// 继续使用登录期限，不让普通 send 的写超时延长认证预算。
	err := c.out.Write(c.conn, wire.AuthOK, &pb.AuthOk{DeviceId: c.device, Config: c.config()})
	c.event.Duration = time.Now().UnixMilli() - c.event.At
	c.event.At = time.Now().UnixMilli()
	c.event.Result = "connected"
	if err != nil {
		c.event.Result = failureKind(err)
		c.service.counts.WithLabelValues("login_auth_ok_" + c.event.Result).Inc()
	}
	c.service.events.add(c.event)
	if err != nil {
		return err
	}
	c.connected.Store(c.event.At)
	c.last.Store(c.event.At)
	c.recordActivity(0)
	if err = c.conn.SetDeadline(time.Time{}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	frames := make(chan wire.Frame, 8)
	go c.read(ctx, frames)
	defer func() {
		cancel()
		c.conn.Close()
		for range frames {
		}
		// 已交给批处理的回执先落库，再注销会话。不能在此持有 gate 或 live 的锁。
		for c.processing > 0 {
			<-c.receipts
			c.processing--
		}
	}()
	c.notify()
	wait := func() time.Duration { return time.Duration(c.heartbeat.Load()+60) * time.Second }
	heartbeat := time.NewTimer(wait())
	defer heartbeat.Stop()
	oldest := time.NewTimer(ackTimeout)
	defer oldest.Stop()
	probing := false
	for {
		// 没有在途消息时停掉窗口超时计时器，空闲连接仅保留心跳截止时间。
		var overdue <-chan time.Time
		oldest.Stop()
		if len(c.outstanding) > 0 {
			next := ackTimeout
			for _, flight := range c.outstanding {
				next = min(next, time.Until(flight.until))
			}
			oldest.Reset(next)
			overdue = oldest.C
		}
		incoming := frames
		if c.processing == window {
			incoming = nil
		}
		select {
		case <-ctx.Done():
			return c.disconnect("shutdown")
		case reason := <-c.quit:
			return c.disconnect(reason)
		case <-heartbeat.C:
			if probing {
				c.service.counts.WithLabelValues("heartbeat_timeout").Inc()
				return c.disconnect("timeout")
			}
			if err := c.send(wire.Ping, nil); err != nil {
				return err
			}
			probing = true
			heartbeat.Reset(30 * time.Second)
		case <-overdue:
			return c.disconnect("ack_timeout")
		case result := <-c.receipts:
			c.processing--
			if result.err != nil {
				if errors.Is(result.err, wire.ErrFrame) {
					_ = c.send(wire.Error, &pb.Error{Code: "INVALID_RECEIPT"})
				}
				return result.err
			}
			for _, id := range result.ids {
				c.bytes -= c.outstanding[id].size
				delete(c.outstanding, id)
			}
			// 只有窗口曾满或通道重新启用时才需补拉，普通收件无需再查一次空页。
			if c.blocked || c.rescan.Load() {
				c.notify()
			}
			if err := c.send(wire.ReceiptOK, &pb.ReceiptOk{RequestSequence: result.seq}); err != nil {
				return err
			}
		case f, ok := <-incoming:
			if !ok {
				return nil
			}
			if c.service.find(c.channel) != c {
				return nil
			}
			c.last.Store(time.Now().UnixMilli())
			if err := c.handle(ctx, f); err != nil {
				if errors.Is(err, wire.ErrFrame) {
					_ = c.send(wire.Error, &pb.Error{Code: "INVALID_FRAME"})
				}
				return err
			}
			probing = false
			heartbeat.Reset(wait())
		case <-c.wake:
			if c.service.find(c.channel) != c {
				return nil
			}
			if err := c.fill(ctx); err != nil {
				return err
			}
		}
	}
}

func (c *session) disconnect(reason string) error {
	c.ended = reason
	delay := uint32(5)
	if reason == "revoke" || reason == "replaced" {
		delay = 0
	}
	return c.send(wire.Disconnect, &pb.Disconnect{Reason: reason, RetryAfterSeconds: delay})
}

func (c *session) handle(ctx context.Context, f wire.Frame) error {
	switch f.Type {
	case wire.Ping:
		return c.send(wire.Pong, nil)
	case wire.Pong:
		return nil
	case wire.Config:
		var cfg pb.Config
		if proto.Unmarshal(f.Body, &cfg) != nil || cfg.HeartbeatSeconds < c.minHeartbeat || cfg.HeartbeatSeconds > c.maxHeartbeat {
			return wire.ErrFrame
		}
		c.heartbeat.Store(int64(cfg.HeartbeatSeconds))
		return c.send(wire.Config, c.config())
	case wire.Sync:
		c.syncing = true
		c.notify()
		return nil
	case wire.Ack, wire.Read:
		var req pb.Receipt
		if proto.Unmarshal(f.Body, &req) != nil || len(req.DeliveryIds) < 1 || len(req.DeliveryIds) > window {
			return wire.ErrFrame
		}
		// 快照记录本次已发送的 ID；写库协程不能与发送协程并发访问窗口映射。
		r := receipt{c: c, seq: f.Seq, ids: req.DeliveryIds, read: f.Type == wire.Read}
		seen := make(map[string]struct{}, len(r.ids))
		for i, id := range r.ids {
			if _, dup := seen[id]; dup || len(id) != 26 || strings.IndexByte(id, 0) >= 0 {
				return wire.ErrFrame
			}
			seen[id] = struct{}{}
			if _, ok := c.outstanding[id]; ok {
				r.sent |= 1 << i
			}
		}
		select {
		case c.service.pending <- r:
			c.processing++
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	case wire.Error:
		return io.EOF
	default:
		return wire.ErrFrame
	}
}

// SQLite 游标必须在写网络之前关闭，否则慢设备会长期占用读连接并阻止 WAL 检查点。
func (c *session) page(ctx context.Context) ([]*pb.Push, error) {
	rows, err := c.service.db.Read.QueryContext(ctx, `SELECT i.seq,i.delivery_id,d.message_id,d.rendered_payload_json,m.created_at_ms,i.expires_ms,i.enqueued_ms
 FROM push_inbox i JOIN deliveries d ON d.id=i.delivery_id JOIN messages m ON m.id=d.message_id JOIN channels c ON c.id=d.channel_id
 WHERE i.device_id=? AND i.seq>? AND i.ack_ms IS NULL AND i.cancelled=0 AND i.expires_ms>?
 AND (c.enabled=1 OR d.kind='test') ORDER BY i.seq LIMIT ?`, c.device, c.cursor, time.Now().UnixMilli(), window-len(c.outstanding))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var page []*pb.Push
	size := 0
	for rows.Next() {
		var raw []byte
		p := new(pb.Push)
		if err = rows.Scan(&p.Sequence, &p.DeliveryId, &p.MessageId, &raw, &p.CreatedAt, &p.ExpiresAt, &p.EnqueuedAt); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(raw, p); err != nil {
			return nil, err
		}
		size += proto.Size(p)
		page = append(page, p)
		if size >= windowBytes-c.bytes {
			break
		}
	}
	return page, rows.Err()
}

func (c *session) fill(ctx context.Context) error {
	// 启用时保留现有连接。先等已发测试消息确认，再从头扫描被暂停的普通消息。
	if c.rescan.Load() {
		if len(c.outstanding) > 0 {
			return nil
		}
		c.rescan.Store(false)
		c.cursor = 0
		c.syncing = true
	}
	c.blocked = true
	if len(c.outstanding) >= window || c.bytes >= windowBytes {
		return nil
	}
	page, err := c.page(ctx)
	if err != nil {
		return err
	}
	skipped := false
	for _, p := range page {
		if c.service.find(c.channel) != c {
			return net.ErrClosed
		}
		n := proto.Size(p)
		if n+c.bytes > windowBytes {
			return nil
		}
		if p.ExpiresAt <= time.Now().UnixMilli() {
			skipped = true
			c.cursor = p.Sequence
			continue
		}
		if err := c.send(wire.Push, p); err != nil {
			return err
		}
		if c.syncing {
			c.service.counts.WithLabelValues("sync_push").Inc()
		}
		c.cursor = p.Sequence
		c.outstanding[p.DeliveryId] = flight{n, time.Now().Add(ackTimeout)}
		c.bytes += n
	}
	if len(c.outstanding) == window || c.bytes >= windowBytes {
		return nil
	}
	// 查库和发送之间刚过期的消息占用了分页名额，却不会收到 ACK 来触发下一页。
	if skipped {
		c.notify()
		return nil
	}
	c.blocked = false
	if c.syncing {
		c.syncing = false
		return c.send(wire.SyncEnd, &pb.SyncEnd{LastSequence: c.cursor})
	}
	return nil
}
