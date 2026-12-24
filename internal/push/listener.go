package push

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"
)

var ErrListen = errors.New("cannot start push listener")

// 监听器的生命周期与设备注册表分离。切换时先等旧连接和回执批处理退出，
// 再允许下一次 Serve 使用同一组设备、指标及数据库。
type listenerState struct {
	mu      sync.Mutex
	cancel  context.CancelFunc
	done    chan struct{}
	closing bool
}

func (s *Service) Bind() string { return s.cfg.Bind }

func (s *Service) Enabled() bool {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.cfg.Enabled
}

func (s *Service) setEndpoint(enabled bool, addr string) {
	s.configMu.Lock()
	s.cfg.Enabled, s.cfg.PublicAddr = enabled, addr
	s.configMu.Unlock()
}

// Prepare 在设置落库前预留 TCP 端口，事务成功才启动协议处理。调用方必须
// 在保存结束时调用返回的函数，传入提交结果；失败时旧监听器保持原状。
func (s *Service) Prepare(enabled bool, addr string) (func(bool), error) {
	state := &s.listener
	state.mu.Lock()
	if state.closing {
		state.mu.Unlock()
		return nil, ErrListen
	}
	if state.done != nil {
		select {
		case <-state.done:
			state.cancel()
			state.cancel, state.done = nil, nil
		default:
		}
	}
	var ln net.Listener
	if enabled && state.done == nil {
		var err error
		ln, err = net.Listen("tcp", s.cfg.Bind)
		if err != nil {
			state.mu.Unlock()
			return nil, fmt.Errorf("%w: %v", ErrListen, err)
		}
		if err := s.loadIdentity(context.Background(), time.Now()); err != nil {
			ln.Close()
			state.mu.Unlock()
			s.log.Error("cannot load push TLS identity", "error", err)
			return nil, fmt.Errorf("%w: %w", ErrIdentity, err)
		}
	}
	return func(commit bool) {
		defer state.mu.Unlock()
		if !commit {
			if ln != nil {
				ln.Close()
			}
			return
		}
		if !enabled {
			s.stopLocked()
			return
		}
		s.setEndpoint(true, addr)
		if ln == nil {
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		done := make(chan struct{})
		state.cancel, state.done = cancel, done
		s.log.Info("NRP/2 TLS listener started", "bind", ln.Addr().String())
		go func() {
			defer close(done)
			if err := s.Serve(ctx, ln); err != nil {
				s.setEndpoint(false, "")
				s.log.Error("push listener stopped", "error", err)
			}
		}()
	}, nil
}

func (s *Service) stopLocked() {
	s.setEndpoint(false, "")
	if s.listener.cancel != nil {
		s.listener.cancel()
		<-s.listener.done
		s.listener.cancel, s.listener.done = nil, nil
	}
}

// Close 阻止关机时尚未完成的 HTTP 设置请求重新启动监听。
func (s *Service) Close() {
	s.listener.mu.Lock()
	defer s.listener.mu.Unlock()
	s.listener.closing = true
	s.stopLocked()
}
