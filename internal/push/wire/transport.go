package wire

import (
	"context"
	"net"

	"github.com/coder/websocket"
)

const (
	WSPath  = "/v2/push"
	WSChunk = 64 << 10
)

func Subprotocol(inner bool) string {
	if inner {
		return "nrp2.tls"
	}
	return "nrp2"
}

// WebSocket 只承载连续二进制字节流。分块边界与 TLS 记录、NRP 帧相互独立。
type wsStream struct {
	net.Conn
	ws *websocket.Conn
}

func WebSocketStream(ws *websocket.Conn) net.Conn {
	c := websocket.NetConn(context.Background(), ws, websocket.MessageBinary)
	// NetConn 会重置库的默认读取上限，必须在转换后重新限制。
	ws.SetReadLimit(WSChunk)
	return &wsStream{c, ws}
}

func (s *wsStream) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		size := min(len(p), WSChunk)
		written, err := s.Conn.Write(p[:size])
		n += written
		if err != nil {
			return n, err
		}
		p = p[size:]
	}
	return n, nil
}

// 会话已自行发送 DISCONNECT，不能在成批停机时再等待 WebSocket 关闭握手。
func (s *wsStream) Close() error {
	err := s.ws.CloseNow()
	// 关闭库的流适配器以释放 deadline 定时器与上下文。底层已关闭，无须等待对端回应。
	s.Conn.Close()
	return err
}
