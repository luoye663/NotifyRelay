package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/luoye663/NotifyRelay/internal/push/pb"
	"github.com/luoye663/NotifyRelay/internal/push/wire"
	"github.com/prometheus/client_golang/prometheus"
)

// Agent 只持有本站 TLS 身份，设备密钥及回执事务始终由主节点管理。
func NewEdge(cfg Options, path string, forward func(context.Context, net.Conn, string, string), log *slog.Logger) (*Service, error) {
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		key, e := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
		if e != nil {
			return nil, e
		}
		raw, e = x509.MarshalECPrivateKey(key)
		if e != nil {
			return nil, e
		}
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if e != nil {
			return nil, e
		}
		_, e = f.Write(raw)
		if e = errors.Join(e, f.Close()); e != nil {
			return nil, e
		}
	} else if err != nil {
		return nil, err
	}
	key, err := x509.ParseECPrivateKey(raw)
	if err != nil || key.Curve != elliptic.P256() {
		return nil, ErrIdentity
	}
	s := New(nil, nil, cfg, prometheus.NewRegistry(), log)
	s.forward = forward
	s.renew = func() error {
		cert, err := issueCertificate(key, time.Now())
		if err != nil {
			return err
		}
		s.certificate.Store(cert)
		return nil
	}
	return s, s.renew()
}

// 主节点维护逻辑会话、发送窗口及回执队列，不监听设备端口。
func (s *Service) StartMaster(enabled bool) {
	s.master = true
	s.cfg.Enabled = enabled
	s.routes = Routes{Mode: "auto", InnerTLS: true, MaxHeartbeat: 60}
	s.listener.run = s.startRun()
}

func (s *Service) EnableMaster(enabled bool) {
	s.configMu.Lock()
	s.cfg.Enabled = enabled
	s.configMu.Unlock()
	if !enabled {
		s.mu.RLock()
		defer s.mu.RUnlock()
		for _, c := range s.live {
			c.stop("disabled")
		}
	}
}

type agentConn struct {
	net.Conn
	id, group, version string
	valid              func() bool
}

func (s *Service) ServeAgent(ctx context.Context, conn net.Conn, id, group, transport, version string, valid func() bool) {
	defer conn.Close()
	s.listener.mu.Lock()
	run := s.listener.run
	if run == nil || s.listener.closing || !s.Enabled() || !run.reserve() {
		s.listener.mu.Unlock()
		return
	}
	run.sessions.Add(1)
	s.listener.mu.Unlock()
	defer run.sessions.Done()
	defer func() { <-run.active }()
	sessionCtx, stop := context.WithCancel(ctx)
	defer stop()
	interrupt := context.AfterFunc(run.ctx, stop)
	defer interrupt()
	closeConn := context.AfterFunc(sessionCtx, func() { conn.Close() })
	defer closeConn()
	maximum := uint32(1200)
	if transport == "wss" {
		maximum = 60
	}
	c, err := s.login(sessionCtx, &agentConn{conn, id, group, version, valid}, transport, version != "", maximum)
	<-run.handshakes
	if err == nil {
		s.runSession(sessionCtx, c)
	}
}

// 与登录的最终检查共用 gate，防止策略切换与激活交错时遗漏旧会话。
func (s *Service) DropAgentWSS(id string, inner bool) {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.live {
		if c.agentID == id && c.transport == "wss" && c.innerTLS != inner {
			c.stop("disconnect")
		}
	}
}

func (s *Service) allowed(ctx context.Context, channel, group string) bool {
	var permitted bool
	err := s.db.Read.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels c,`+s.db.JSONEach()+`(c.agent_groups) g WHERE c.id=? AND c.archived_at_ms IS NULL AND g.value=?)`, channel, group).Scan(&permitted)
	return err == nil && permitted
}

// 首次查询使用与 NRP/2 配对相同的临时盐。读取目录不消费配对码，成功认证才激活设备。
func (s *Service) DirectoryChannel(r *http.Request) (string, []byte, bool) {
	id := r.Header.Get("X-Device-ID")
	nonce := r.Header.Get("X-Directory-Nonce")
	if raw, e := encoding.Strict().DecodeString(nonce); e != nil || len(raw) != 32 {
		return "", nil, false
	}
	stamp := r.Header.Get("X-Timestamp")
	ms, err := strconv.ParseInt(stamp, 10, 64)
	now := time.Now().UnixMilli()
	if !s.Enabled() || err != nil || ms < now-60000 || ms > now+60000 || len(id) != 26 {
		return "", nil, false
	}
	salt, err := encoding.Strict().DecodeString(r.Header.Get("X-Pairing-Salt"))
	if err != nil {
		return "", nil, false
	}
	ch, key, err := s.credential(r.Context(), &pb.Hello{DeviceId: id, PairingSalt: salt})
	if err != nil && len(salt) == 32 {
		// AUTH_OK 丢失后客户端仍保存首次盐，已激活的设备使用正式凭据验证。
		ch, key, err = s.credential(r.Context(), &pb.Hello{DeviceId: id})
	}
	if err != nil {
		return "", nil, false
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(wire.DirectoryMessage(id, stamp, r.Header.Get("X-Pairing-Salt"), nonce)))
	return ch, key, hmac.Equal([]byte(r.Header.Get("Authorization")), []byte("Device "+encoding.EncodeToString(mac.Sum(nil))))
}

func (s *Service) AgentDevices() map[string]int {
	counts := map[string]int{}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.live {
		if c.connected.Load() != 0 {
			counts[c.agentID]++
		}
	}
	return counts
}

// 内嵌入口复用主库中加密的推送身份。独立的监听器只做传输握手，设备认证和回执仍由主节点统一处理。
func (s *Service) NewEmbeddedEdge(ctx context.Context, forward func(context.Context, net.Conn, string, string)) (*Service, error) {
	s.configMu.RLock()
	cfg := s.cfg
	s.configMu.RUnlock()
	cfg.Enabled = false
	edge := New(s.db, s.secrets, cfg, prometheus.NewRegistry(), s.log)
	edge.forward = forward
	edge.renew = func() error { return edge.loadIdentity(context.Background(), time.Now()) }
	return edge, edge.loadIdentity(ctx, time.Now())
}

// 节点改组后，原组的设备必须重新验证通道授权。
func (s *Service) DropAgentGroup(id, group string) {
	s.gate.Lock()
	defer s.gate.Unlock()
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.live {
		if a, ok := c.conn.(*agentConn); ok && a.id == id && a.group != group {
			c.stop("disconnect")
		}
	}
}
