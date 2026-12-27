package push

import (
	"context"
	"errors"
	"fmt"
	"net"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/config"
)

var ErrListen = errors.New("cannot start push listener")

type Routes struct {
	Mode         string `json:"mode"`
	Address      string `json:"address,omitempty"`
	WSSURL       string `json:"wss_url,omitempty"`
	InnerTLS     bool   `json:"inner_tls"`
	MaxHeartbeat int    `json:"max_heartbeat"`
}

func (r Routes) TCP() bool { return r.Mode == "tcp" || r.Mode == "auto" }
func (r Routes) WS() bool  { return r.Mode == "wss" || r.Mode == "auto" }

// 仅向设备发布允许使用的线路，尤其不能在仅 WSS 模式下泄露源站直连地址。
func (r Routes) public() Routes {
	if !r.TCP() {
		r.Address = ""
	}
	if !r.WS() {
		r.WSSURL = ""
		r.InnerTLS = true
		r.MaxHeartbeat = 1200
	}
	return r
}

type listenerState struct {
	mu      sync.Mutex
	closing bool
	tcp, ws *endpoint
	run     *pushRun
}

func (s *Service) Bind() string   { return s.cfg.Bind }
func (s *Service) WSBind() string { return s.cfg.WSBind }
func (s *Service) Enabled() bool {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.cfg.Enabled
}
func (s *Service) Listening() (bool, bool) {
	s.configMu.RLock()
	defer s.configMu.RUnlock()
	return s.cfg.Enabled && s.routes.TCP(), s.cfg.Enabled && s.routes.WS()
}

func (s *Service) Prepare(enabled bool, addr string) (func(bool), error) {
	return s.PrepareRoutes(enabled, Routes{Mode: "tcp", Address: addr, InnerTLS: true, MaxHeartbeat: 60})
}

// 先预留所有新增端口，再提交配置。任一端口冲突或数据库写入失败时旧监听完全保留。
func (s *Service) PrepareRoutes(enabled bool, routes Routes) (func(bool), error) {
	// 启动时直接读取持久化设置，也必须拒绝未知模式和损坏的线路策略。
	if enabled && ((!routes.TCP() && !routes.WS()) ||
		(routes.TCP() && !config.ValidPushAddress(routes.Address, true)) ||
		(routes.WS() && (!config.ValidWSSURL(routes.WSSURL) || routes.MaxHeartbeat < 30 || routes.MaxHeartbeat > 1200))) {
		return nil, fmt.Errorf("%w: invalid transport settings", ErrListen)
	}
	state := &s.listener
	state.mu.Lock()
	var tcp, ws net.Listener
	rollback := func() {
		if tcp != nil {
			tcp.Close()
		}
		if ws != nil {
			ws.Close()
		}
		state.mu.Unlock()
	}
	if state.closing {
		rollback()
		return nil, ErrListen
	}
	var err error
	if enabled && routes.TCP() && state.tcp == nil {
		tcp, err = net.Listen("tcp", s.cfg.Bind)
	}
	if err == nil && enabled && routes.WS() && state.ws == nil {
		ws, err = net.Listen("tcp", s.cfg.WSBind)
	}
	if err != nil {
		rollback()
		return nil, fmt.Errorf("%w: %v", ErrListen, err)
	}
	if enabled && state.run == nil && s.forward == nil {
		if err := s.loadIdentity(context.Background(), time.Now()); err != nil {
			rollback()
			s.log.Error("cannot load push TLS identity", "error", err)
			return nil, fmt.Errorf("%w: %w", ErrIdentity, err)
		}
	}
	return func(commit bool) {
		if !commit {
			rollback()
			return
		}
		defer state.mu.Unlock()
		if !enabled {
			s.stopLocked()
			return
		}
		if state.run == nil {
			state.run = s.startRun()
		}
		s.configMu.Lock()
		old := s.routes
		s.cfg.Enabled, s.cfg.PublicAddr, s.routes = true, routes.Address, routes
		s.configMu.Unlock()
		if !routes.TCP() {
			state.tcp.stop()
			state.tcp = nil
		}
		if !routes.WS() {
			state.ws.stop()
			state.ws = nil
		}
		if tcp != nil {
			state.tcp = state.run.start(tcp, false)
		}
		if ws != nil {
			state.ws = state.run.start(ws, true)
		}
		// 安全策略变化时结束不符合新策略的连接，禁止协商降级。仅改地址不打断会话。
		if routes.WS() && old.WS() && (old.InnerTLS != routes.InnerTLS || old.MaxHeartbeat != routes.MaxHeartbeat) {
			s.mu.RLock()
			for _, c := range s.live {
				if c.transport == "wss" && (c.innerTLS != routes.InnerTLS || c.maxHeartbeat != uint32(routes.MaxHeartbeat)) {
					c.stop("disconnect")
				}
			}
			s.mu.RUnlock()
		}
	}, nil
}

func (s *Service) stopLocked() {
	s.configMu.Lock()
	s.cfg.Enabled = false
	s.configMu.Unlock()
	st := &s.listener
	if st.run != nil {
		timer := time.AfterFunc(5*time.Second, st.run.stopFlush)
		defer timer.Stop()
		st.tcp.stop()
		st.ws.stop()
		st.tcp, st.ws = nil, nil
		st.run.finish()
		st.run = nil
	}
}

func (s *Service) Close() {
	s.listener.mu.Lock()
	defer s.listener.mu.Unlock()
	s.listener.closing = true
	s.stopLocked()
}
