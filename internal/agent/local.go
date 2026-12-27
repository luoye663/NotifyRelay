package agent

import (
	"context"
	"errors"
	"net"
	"net/http"
	"os"
	"syscall"
	"time"
)

// 套接字必须放在仅主节点与可信 Agent 可访问的目录。绝不移除普通文件或活动监听器。
func (h *Hub) ListenLocal(ctx context.Context, path string) (func(), error) {
	if info, err := os.Lstat(path); err == nil && info.Mode()&os.ModeSocket != 0 {
		c, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			c.Close()
			return nil, errors.New("agent socket already in use")
		}
		if errors.Is(err, syscall.ECONNREFUSED) {
			if err = os.Remove(path); err != nil {
				return nil, err
			}
		}
	}
	ln, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err = os.Chmod(path, 0660); err != nil {
		ln.Close()
		return nil, err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET "+Path, func(w http.ResponseWriter, r *http.Request) { h.serve(w, r, true) })
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go srv.Serve(ln)
	stop := context.AfterFunc(ctx, func() { srv.Close() })
	return func() { stop(); srv.Close() }, nil
}

func (h *Hub) Listening() (tcp, ws bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for _, p := range h.peers {
		if h.pushEnabled && p.node.Push && p.pushReady && p.Err() == nil {
			tcp = tcp || p.node.Address != ""
			ws = ws || p.node.WSSURL != ""
		}
	}
	return
}
