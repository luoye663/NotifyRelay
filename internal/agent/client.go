package agent

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log/slog"
	randv2 "math/rand/v2"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type Options struct {
	updates           *update.Manager
	Master, Dir, Code string
	Push              push.Options
	Client            *http.Client
}

func (o Options) dialConfig() (string, *websocket.DialOptions, error) {
	u, err := url.Parse(o.Master)
	if err != nil || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return "", nil, ErrInput
	}
	client := &http.Client{}
	if o.Client != nil {
		*client = *o.Client
	}
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	target := o.Master
	switch {
	case u.Scheme == "unix" && u.Host == "" && filepath.IsAbs(u.Path):
		target = "ws://localhost" + Path
		client.Transport = &http.Transport{DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{}).DialContext(ctx, "unix", u.Path)
		}}
	case u.Scheme == "wss" && u.Hostname() != "" && u.Path == Path:
	default:
		return "", nil, errors.New("agent master must be unix:///absolute/path or wss://host" + Path)
	}
	return target, &websocket.DialOptions{HTTPClient: client, Subprotocols: []string{protocol}}, nil
}

func Run(ctx context.Context, o Options, log *slog.Logger) error {
	target, dial, err := o.dialConfig()
	if err != nil {
		return err
	}
	if err = os.MkdirAll(o.Dir, 0700); err != nil {
		return err
	}
	id, err := loadIdentity(o.Dir, o.Code)
	if err != nil {
		return err
	}
	log.Info("agent identity loaded", "node", id.Node, "master_fingerprint", id.Master)
	delay := time.Second
	o.Code = ""
	o.updates = update.New(o.Dir)
	for ctx.Err() == nil {
		attempt, stop := context.WithTimeout(ctx, 10*time.Second)
		c, _, err := websocket.Dial(attempt, target, dial)
		stop()
		if err == nil {
			active, runErr := o.serve(ctx, c, id, log)
			c.CloseNow()
			if runErr == update.ErrRestart {
				return runErr
			}
			if active {
				delay = time.Second
			}
			err = runErr
		}
		if ctx.Err() != nil {
			break
		}
		log.Warn("agent disconnected, retrying", "error", err, "backoff", delay)
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(delay/2 + randv2.N(delay/2)):
		}
		delay = min(30*time.Second, delay*2)
	}
	return nil
}

func (o Options) serve(ctx context.Context, c *websocket.Conn, identity identity, log *slog.Logger) (bool, error) {
	if c.Subprotocol() != protocol {
		return false, ErrInput
	}
	l := newLink(ctx, c)
	defer l.cancel()
	edge, err := push.NewEdge(o.Push, filepath.Join(o.Dir, "push.key"), func(ctx context.Context, conn net.Conn, transport, version string) {
		id := rand.Text()
		stream, child := l.add(id, conn)
		if stream == nil {
			return
		}
		closeOnStop := context.AfterFunc(ctx, stream.stop)
		defer closeOnStop()
		l.send(&pb.Envelope{Kind: pb.Envelope_OPEN, Id: id, Transport: transport, TlsVersion: version})
		l.pipe(child, id, stream)
	}, log)
	if err != nil {
		return false, err
	}
	defer edge.Close()
	pin, _ := edge.TLSIdentity()
	auth, stop := context.WithTimeout(ctx, 10*time.Second)
	if err = l.authenticate(auth, identity, strings.HasPrefix(o.Master, "unix:"), pin, buildinfo.Version); err != nil {
		stop()
		return false, err
	}
	m, err := l.read(auth)
	stop()
	var node Node
	if err != nil || m.Kind != pb.Envelope_WELCOME || m.Version != l.masterVersion || !m.SelfUpdate || json.Unmarshal(m.Data, &node) != nil || !node.valid() || node.ID != identity.Node {
		return false, errors.New("registration or authentication failed")
	}
	configure := func(m *pb.Envelope) *pb.Envelope {
		enabled := m.PushEnabled
		ack := &pb.Envelope{Kind: pb.Envelope_CONFIG_ACK, PushEnabled: node.Push && enabled, InnerTls: m.InnerTls, Generation: m.Generation}
		if node.Push {
			routes := node.Routes()
			routes.InnerTLS = m.InnerTls
			start, e := edge.PrepareRoutes(enabled, routes)
			if e != nil {
				ack.Error = "listen"
				log.Error("push listener failed", "error", e)
			} else {
				start(true)
			}
		}
		return ack
	}
	ack := configure(m)
	master := l.masterVersion
	if update.InTrial() {
		if ack.Error != "" || master != buildinfo.Version {
			return false, ErrInput
		}
		if err = update.Commit(o.Dir); err != nil {
			return false, err
		}
		o.updates.Committed()
	}
	state, err := l.signedUpdate(identity.Key, pb.Envelope_CONFIG_ACK, o.updates.Status())
	if err != nil {
		return false, err
	}
	ack.SelfUpdate, ack.Data, ack.Signature = true, state.Data, state.Signature
	if err = l.write(ack); err != nil {
		return true, err
	}
	l.start()
	var seq uint64
	o.updates.OnProgress(func(s update.Status) {
		l.sendStatus(identity.Key, s)
	})
	defer o.updates.OnProgress(nil)
	// 认证期间后台下载仍在推进，订阅后补发一次快照以免漏掉就绪事件。
	l.sendStatus(identity.Key, o.updates.Status())
	log.Info("agent connected", "node", node.ID, "delivery", node.Delivery, "push", node.Push && m.PushEnabled && ack.Error == "")
	var wg sync.WaitGroup
	defer func() { l.cancel(); wg.Wait() }()
	active := map[string]int64{}
	cache := &providerCache{}
	configs := newCache(l)
	for {
		m, err = l.read(l)
		if err != nil {
			return true, err
		}
		switch m.Kind {
		case pb.Envelope_UPDATE_COMMAND:
			if err = l.applyUpdate(identity, m, &seq, master, active, o.updates); err != nil {
				return true, err
			}
		case pb.Envelope_CONFIG:
			l.send(configure(m))
		case pb.Envelope_CHANNEL_INVALIDATE, pb.Envelope_CHANNEL_CONFIG, pb.Envelope_CHANNEL_CONFIG_REJECT:
			if !node.Delivery || !configs.update(m) {
				return true, ErrInput
			}
		case pb.Envelope_TASK:
			if !node.Delivery || m.Task == nil || m.Id == "" || m.Task.ChannelId == "" || m.Task.ConfigVersion < 1 {
				return true, ErrInput
			}
			if _, ok := active[m.Id]; ok {
				continue
			}
			if len(active) >= 1024 {
				now := time.Now().UnixMilli()
				for token, deadline := range active {
					if now >= deadline {
						delete(active, token)
					}
				}
			}
			if len(active) >= 1024 {
				return true, errors.New("too many unconfirmed tasks")
			}
			active[m.Id] = m.Task.DeadlineMs
			l.send(&pb.Envelope{Kind: pb.Envelope_TASK_ACK, Id: m.Id})
			wg.Add(1)
			go func(v *pb.Envelope) {
				defer wg.Done()
				result := configs.run(cache, v)
				l.send(&pb.Envelope{Kind: pb.Envelope_RESULT, Id: v.Id, Result: result})
			}(m)
		case pb.Envelope_RESULT_ACK:
			delete(active, m.Id)
		case pb.Envelope_DATA, pb.Envelope_CLOSE:
			l.route(m)
		case pb.Envelope_DISCONNECT:
			return true, nil
		default:
			return true, ErrInput
		}
	}
}

type providerCache struct {
	mu       sync.Mutex
	options  builtin.RegistryOptions
	registry *providers.Registry
}

func (c *providerCache) provider(opt builtin.RegistryOptions, name string) (providers.Provider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.registry == nil || c.options != opt {
		r, e := builtin.NewRegistryWithOptions(opt)
		if e != nil {
			return nil, e
		}
		c.registry, c.options = r, opt
	}
	return c.registry.Provider(name)
}

// 每个通道配置版本独占一个 sendConfig，内嵌和独立 Agent 共用。只缓存静态
// 校验通过的只读配置，代理和私网访问策略仍由每个任务选择，目的地址在 Send 时核对。
type sendConfig struct {
	provider string
	mu       sync.Mutex
	raw      []byte
	secrets  map[string]string
	decoded  any
	ready    bool
}

func (c *sendConfig) load(ctx context.Context, p providers.Provider) (any, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ready {
		return c.decoded, true
	}
	value, err := p.DecodeConfig(c.raw, c.secrets)
	if err != nil || p.ValidateConfig(ctx, value) != nil {
		return nil, false
	}
	// 解码可能展开配置和凭据，成功后不再同时保留原始输入。配置失效或
	// 过期时随原缓存条目一起释放，已开始的调用仍持有自己的只读快照。
	c.raw, c.secrets = nil, nil
	c.decoded, c.ready = value, true
	return value, true
}

func (c *providerCache) execute(parent context.Context, t *pb.Task, config *sendConfig, current func() bool) *pb.Result {
	r, duration, ok := c.deliver(parent, invocation{
		timeout: t.TimeoutMs, deadline: time.UnixMilli(t.DeadlineMs), proxy: t.Proxy, private: t.PrivateTargets,
		config: config, payload: t.Payload,
	}, current)
	if !ok {
		return nil
	}
	out := &pb.Result{DurationMs: duration, Success: r.Success, Retryable: r.Retryable, RetryAfterMs: r.RetryAfter.Milliseconds(), Status: int32(r.HTTPStatus), Code: r.ProviderCode, MessageId: r.ProviderMessageID, Excerpt: r.ResponseExcerpt}
	if r.Err != nil {
		out.Error = r.Err.Error()
	}
	return out
}

// 两种 Agent 共用执行器，进程内投递直接传递平台参数与结果。
type invocation struct {
	timeout  int64
	deadline time.Time
	proxy    string
	private  bool
	config   *sendConfig
	payload  []byte
}

func (c *providerCache) deliver(parent context.Context, t invocation, current func() bool) (providers.SendResult, int64, bool) {
	fail := providers.SendResult{ProviderCode: "CONFIG_INVALID", Err: errors.New("agent configuration invalid")}
	if t.timeout <= 0 || t.timeout > 120000 {
		return fail, 0, true
	}
	remaining := time.Until(t.deadline)
	if remaining <= 0 {
		return providers.SendResult{ProviderCode: "TIMEOUT", Retryable: true, Err: errors.New("lease expired")}, 0, true
	}
	ctx, stop := context.WithTimeout(parent, min(remaining, time.Duration(t.timeout)*time.Millisecond))
	defer stop()
	p, err := c.provider(builtin.RegistryOptions{AllowPrivateWebhookTargets: t.private, UseOutboundProxy: t.proxy != "", OutboundProxyURL: t.proxy}, t.config.provider)
	if err != nil {
		return fail, 0, true
	}
	conf, ok := t.config.load(ctx, p)
	if !ok {
		return fail, 0, true
	}
	var payload any
	if json.Unmarshal(t.payload, &payload) != nil {
		return providers.SendResult{ProviderCode: "PAYLOAD_INVALID", Err: errors.New("invalid payload")}, 0, true
	}
	if !current() {
		return providers.SendResult{}, 0, false
	}
	now := time.Now()
	r := p.Send(ctx, conf, providers.RenderedPayload{Value: payload})
	return r, time.Since(now).Milliseconds(), true
}
