package agent

import (
	"context"
	"errors"
	"net"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"google.golang.org/protobuf/proto"
)

const Path = "/api/agent/v1/connect"
const protocol = "notifyrelay.agent.v1"
const maxFrame = 8 << 20

type link struct {
	context.Context
	cancel        context.CancelFunc
	conn          *websocket.Conn
	control, data chan *pb.Envelope
	rtt           atomic.Int64
	mu            sync.Mutex
	streams       map[string]*stream
}

func newLink(parent context.Context, conn *websocket.Conn) *link {
	ctx, cancel := context.WithCancel(parent)
	conn.SetReadLimit(maxFrame)
	return &link{Context: ctx, cancel: cancel, conn: conn, control: make(chan *pb.Envelope, 128), data: make(chan *pb.Envelope, 128), streams: map[string]*stream{}}
}

func (l *link) read(ctx context.Context) (*pb.Envelope, error) {
	typ, b, e := l.conn.Read(ctx)
	if e != nil {
		return nil, e
	}
	v := new(pb.Envelope)
	if typ != websocket.MessageBinary || proto.Unmarshal(b, v) != nil {
		return nil, errors.New("invalid agent frame")
	}
	return v, nil
}

func (l *link) write(v *pb.Envelope) error {
	ctx, cancel := context.WithTimeout(l, 10*time.Second)
	defer cancel()
	b, err := proto.Marshal(v)
	if err != nil {
		return err
	}
	return l.conn.Write(ctx, websocket.MessageBinary, b)
}

func (l *link) send(v *pb.Envelope) bool {
	q := l.control
	if v.Kind == pb.Envelope_DATA || v.Kind == pb.Envelope_CLOSE || v.Kind == pb.Envelope_TASK {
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
	go func() {
		defer l.cancel()
		for {
			var v *pb.Envelope
			select {
			case <-l.Done():
				return
			case v = <-l.control:
			default:
				select {
				case <-l.Done():
					return
				case v = <-l.control:
				case v = <-l.data:
				}
			}
			if l.write(v) != nil {
				return
			}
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
				s.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err := s.conn.Write(b); err != nil {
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
