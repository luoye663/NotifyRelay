package agent

import (
	"context"
	"crypto/mldsa"
	"crypto/tls"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"google.golang.org/protobuf/proto"
)

const Path = "/api/agent/v4/connect"
const protocol = "notifyrelay.agent.v4"
const maxFrame = 8 << 20

// ML-DSA-65 公钥和签名合计 5261 字节，认证完成前仍限制单帧大小。
const authFrame = 8 << 10

type link struct {
	challenge     []byte
	remoteKey     *mldsa.PublicKey
	masterVersion string
	context.Context
	cancel        context.CancelFunc
	conn          *websocket.Conn
	secure        *tls.Conn
	readLimit     uint32
	readBuf       frameBuffer
	writeBuf      frameBuffer
	control, data chan *pb.Envelope
	incoming      []*pb.Envelope
	batches       batchStats
	rtt           atomic.Int64
	mu            sync.Mutex
	streams       map[string]*stream
}

func newLink(parent context.Context, conn *websocket.Conn) *link {
	ctx, cancel := context.WithCancel(parent)
	conn.SetReadLimit(authFrame)
	context.AfterFunc(ctx, func() { conn.CloseNow() })
	return &link{Context: ctx, readLimit: authFrame, cancel: cancel, conn: conn, control: make(chan *pb.Envelope, 128), data: make(chan *pb.Envelope, 128), streams: map[string]*stream{}}
}

func (l *link) enableTLS(ctx context.Context, config *tls.Config, server bool) error {
	// 只约束主服务与 Agent 的隧道，手机推送与外层 WSS 继续使用各自的 TLS 配置。
	config.CurvePreferences = []tls.CurveID{tls.X25519MLKEM768}
	stream := wire.WebSocketStream(l.conn)
	context.AfterFunc(l, func() { stream.Close() })
	if server {
		l.secure = tls.Server(stream, config)
	} else {
		l.secure = tls.Client(stream, config)
	}
	if err := l.secure.HandshakeContext(ctx); err != nil {
		return err
	}
	if !server {
		// 除签名策略绑定的证书指纹外，V4 还固定短期证书的签名算法。
		certs := l.secure.ConnectionState().PeerCertificates
		if len(certs) != 1 {
			return ErrInput
		}
		pub, ok := certs[0].PublicKey.(*mldsa.PublicKey)
		if !ok || pub.Parameters() != mldsa.MLDSA65() {
			return ErrInput
		}
	}
	return nil
}

// 收发协程各自复用一个缓冲区，编解码后清空。超过 16 KiB 的帧单独分配，
// 避免长连接长期保留偶发的大载荷。
const maxFrameBuffer = 16 << 10

type frameBuffer []byte

func (b *frameBuffer) space(size int) []byte {
	if size > maxFrameBuffer {
		return make([]byte, size)
	}
	if cap(*b) < size {
		*b = make([]byte, max(512, size))
	}
	return (*b)[:size]
}

func (l *link) read(ctx context.Context) (*pb.Envelope, error) {
	if len(l.incoming) > 0 {
		v := l.incoming[0]
		l.incoming = l.incoming[1:]
		if len(l.incoming) == 0 {
			l.incoming = nil
		}
		return v, nil
	}
	var b []byte
	if l.secure == nil {
		typ, raw, err := l.conn.Read(ctx)
		if err != nil {
			return nil, err
		}
		if typ != websocket.MessageBinary {
			return nil, ErrInput
		}
		b = raw
	} else {
		// TLS 记录可能被拆分或合并。认证前先限制长度，再分配缓冲区。
		deadline, _ := ctx.Deadline()
		if err := l.secure.SetReadDeadline(deadline); err != nil {
			return nil, err
		}
		header := l.readBuf.space(4)
		if _, err := io.ReadFull(l.secure, header); err != nil {
			return nil, err
		}
		n := binary.BigEndian.Uint32(header)
		if n == 0 || n > l.readLimit {
			return nil, ErrInput
		}
		b = l.readBuf.space(int(n))
		defer clear(b)
		if _, err := io.ReadFull(l.secure, b); err != nil {
			return nil, err
		}
	}
	v := new(pb.Envelope)
	if !boundedItems(b, false) || (proto.UnmarshalOptions{RecursionLimit: 8}).Unmarshal(b, v) != nil || !validFrame(v, len(b)) {
		return nil, errors.New("invalid agent frame")
	}
	if len(v.Items) > 0 {
		if l.readLimit != maxFrame {
			return nil, ErrInput
		}
		l.batches.observe(v)
		l.incoming = v.Items[1:]
		return v.Items[0], nil
	}
	return v, nil
}

func (l *link) write(v *pb.Envelope) error {
	_, err := l.writeReady(v, nil)
	return err
}

// collectBatch 遇到不同类型时已取出了下一帧。内层 TLS 承载长度前缀字节流，
// 两个小帧可以一次写出，仍各自编码并保持顺序。返回尚未发送的下一帧。
func (l *link) writeReady(v, next *pb.Envelope) (*pb.Envelope, error) {
	size := proto.Size(v)
	if size > maxFrame {
		return nil, ErrInput
	}
	if l.secure == nil {
		// 仅有外层 WSS 时，WebSocket 消息本身就是帧边界。
		ctx, cancel := context.WithTimeout(l, 10*time.Second)
		defer cancel()
		b, err := proto.Marshal(v)
		if err != nil {
			return nil, err
		}
		return next, l.conn.Write(ctx, websocket.MessageBinary, b)
	}
	size += 4
	var extra *pb.Envelope
	// 控制消息优先。仅合并已就绪的任务和回执，不等下一帧或跨越配置变更。
	if next != nil && len(l.control) == 0 && batchKind(next.Kind) != pb.Envelope_UNKNOWN {
		if total := size + 4 + proto.Size(next); total <= maxFrameBuffer {
			size = total
			extra, next = next, nil
		}
	}
	buf := l.writeBuf.space(size)
	defer clear(buf)
	b, err := appendFrame(buf[:0], v)
	if err == nil && extra != nil {
		b, err = appendFrame(b, extra)
	}
	if err != nil {
		return nil, err
	}
	return next, writeStreamFrame(l.secure, b)
}

// 内层 TLS 和转发给设备的字节流都可能经过 WebSocket。成功后立即停掉
// 本次写超时，避免空闲期间到期的旧回调误取消下一次写入。
func writeStreamFrame(conn net.Conn, b []byte) error {
	if err := conn.SetWriteDeadline(time.Now().Add(10 * time.Second)); err != nil {
		return err
	}
	if n, err := conn.Write(b); err != nil {
		return err
	} else if n != len(b) {
		return io.ErrShortWrite
	}
	return conn.SetWriteDeadline(time.Time{})
}

func appendFrame(dst []byte, v *pb.Envelope) ([]byte, error) {
	start := len(dst)
	b, err := proto.MarshalOptions{}.MarshalAppend(binary.BigEndian.AppendUint32(dst, 0), v)
	if err != nil {
		return nil, err
	}
	binary.BigEndian.PutUint32(b[start:], uint32(len(b)-start-4))
	return b, nil
}

func (l *link) send(v *pb.Envelope) bool {
	q := l.control
	if batchKind(v.Kind) != pb.Envelope_UNKNOWN || v.Kind == pb.Envelope_CHANNEL_CONFIG || v.Kind == pb.Envelope_CHANNEL_INVALIDATE {
		q = l.data
	}
	select {
	case q <- v:
		return true
	case <-l.Done():
		return false
	default:
	}
	// 写入侧等待短时背压，避免并发突发直接触发节点掉线。
	timer := time.NewTimer(5 * time.Second)
	defer timer.Stop()
	select {
	case q <- v:
		return true
	case <-l.Done():
		return false
	case <-timer.C:
		l.cancel()
		return false
	}
}

func (l *link) start() {
	l.readLimit = maxFrame
	if l.secure == nil {
		l.conn.SetReadLimit(maxFrame)
	}
	go func() {
		defer l.cancel()
		var pending *pb.Envelope
		for {
			// 手机流量和安全策略独立优先发送，心跳继续由 WebSocket Ping 维护。
			select {
			case <-l.Done():
				return
			case v := <-l.control:
				if l.write(v) != nil {
					return
				}
				continue
			default:
			}
			if pending == nil {
				select {
				case <-l.Done():
					return
				case v := <-l.control:
					if l.write(v) != nil {
						return
					}
					continue
				case pending = <-l.data:
				}
			}
			frame, next := collectBatch(pending, l.data)
			var err error
			pending, err = l.writeReady(frame, next)
			if err != nil {
				return
			}
			l.batches.observe(frame)
		}
	}()
	go func() {
		defer l.cancel()
		for {
			begin := time.Now()
			ctx, stop := context.WithTimeout(l, 45*time.Second)
			err := l.conn.Ping(ctx)
			stop()
			if err != nil {
				return
			}
			l.rtt.Store(time.Since(begin).Milliseconds())
			select {
			case <-l.Done():
				return
			case <-time.After(15 * time.Second):
			}
		}
	}()
}

// 设备原始帧按连接独立排队。慢设备只关闭自身流，避免在主从读循环里等待手机读写。
type stream struct {
	conn net.Conn
	in   chan []byte
	stop context.CancelFunc
}

func (l *link) add(id string, c net.Conn) (*stream, context.Context) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.streams[id] != nil || len(l.streams) >= 10000 || id == "" || l.Err() != nil {
		c.Close()
		return nil, nil
	}
	ctx, stop := context.WithCancel(l)
	s := &stream{c, make(chan []byte, 160), stop}
	l.streams[id] = s
	context.AfterFunc(ctx, func() { c.Close() })
	return s, ctx
}

func (l *link) pipe(ctx context.Context, id string, s *stream) {
	defer func() {
		s.stop()
		l.mu.Lock()
		delete(l.streams, id)
		l.mu.Unlock()
		l.send(&pb.Envelope{Kind: pb.Envelope_CLOSE, Id: id})
	}()
	go func() {
		for {
			select {
			case <-ctx.Done():
				return
			case b := <-s.in:
				if b == nil {
					s.stop()
					return
				}
				if err := writeStreamFrame(s.conn, b); err != nil {
					s.stop()
					return
				}
			}
		}
	}()
	for {
		buf := make([]byte, 32768)
		n, err := s.conn.Read(buf)
		if n > 0 && !l.send(&pb.Envelope{Kind: pb.Envelope_DATA, Id: id, Data: buf[:n]}) {
			return
		}
		if err != nil {
			return
		}
	}
}

func (l *link) route(m *pb.Envelope) {
	l.mu.Lock()
	s := l.streams[m.Id]
	l.mu.Unlock()
	if s == nil {
		return
	}
	b := m.Data
	if m.Kind == pb.Envelope_CLOSE || len(b) > 32768 {
		b = nil
	}
	select {
	case s.in <- b:
	default:
		s.stop()
	}
}
