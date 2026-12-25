package push

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"sync"

	"github.com/luoye663/NotifyRelay/internal/push/wire"
)

type ConnectionEvent struct {
	At        int64  `json:"at"`
	Transport string `json:"transport"`
	Stage     string `json:"stage"`
	Result    string `json:"result"`
	Duration  int64  `json:"duration_ms"`
	Trace     string `json:"trace"`
	Verified  bool   `json:"verified"`
	device    string
}

// 未验证的 HELLO 只提供检索线索，单独限量，防止伪造设备 ID 挤掉已验证的会话记录。
type recentEvents struct {
	mu   sync.Mutex
	ring [2][]ConnectionEvent
	next [2]int
}

const eventLimit = 2048

func (r *recentEvents) add(e ConnectionEvent) {
	if e.device == "" {
		return
	}
	i := 0
	if e.Verified {
		i = 1
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if len(r.ring[i]) < eventLimit {
		r.ring[i] = append(r.ring[i], e)
	} else {
		r.ring[i][r.next[i]] = e
	}
	r.next[i] = (r.next[i] + 1) % eventLimit
}

func (r *recentEvents) forDevice(id string) []ConnectionEvent {
	r.mu.Lock()
	defer r.mu.Unlock()
	result := []ConnectionEvent{}
	for i, ring := range r.ring {
		count := 0
		for j := 1; j <= len(ring) && count < 20; j++ {
			e := ring[(r.next[i]+len(ring)-j)%len(ring)]
			if e.device == id {
				result = append(result, e)
				count++
			}
		}
	}
	return result
}

func traceID(nonce []byte) string {
	sum := sha256.Sum256(nonce)
	return hex.EncodeToString(sum[:6])
}

func failureKind(err error) string {
	var network net.Error
	switch {
	case errors.Is(err, context.DeadlineExceeded), errors.As(err, &network) && network.Timeout():
		return "timeout"
	case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF), errors.Is(err, net.ErrClosed):
		return "closed"
	case errors.Is(err, wire.ErrFrame):
		return "invalid_frame"
	case errors.Is(err, ErrState), errors.Is(err, sql.ErrNoRows):
		return "binding"
	case errors.Is(err, context.Canceled):
		return "shutdown"
	case errors.As(err, &network):
		return "network"
	default:
		return "internal"
	}
}
