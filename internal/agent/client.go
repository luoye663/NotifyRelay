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
	log.Info("agent identity loaded", "node", id.Node, "master_fingerprint", masterFingerprint(id.Master))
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
	if err != nil || m.Kind != pb.Envelope_WELCOME || json.Unmarshal(m.Data, &node) != nil || !node.valid() || node.ID != identity.Node {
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
	master, supported := m.Version, m.SelfUpdate
	if update.InTrial() {
		if !supported || ack.Error != "" || master != buildinfo.Version {
			return false, ErrInput
		}
		if err = update.Commit(o.Dir); err != nil {
			return false, err
		}
		o.updates.Committed()
	}
	if supported {
		state := l.signedUpdate(identity.Key, pb.Envelope_CONFIG_ACK, o.updates.Status())
		ack.SelfUpdate, ack.Data, ack.Signature = true, state.Data, state.Signature
	}
	if err = l.write(ack); err != nil {
		return true, err
	}
	l.start()
	var seq uint64
	if supported {
		status := o.updates.Status()
		statePlatform, stateBase, stateDisabled := status.Platform, status.Base, status.Disabled
		o.updates.OnProgress(func(p update.Progress) {
			s := update.Status{Current: buildinfo.Version, Progress: p, Platform: statePlatform, Base: stateBase, Disabled: stateDisabled}
			l.send(l.signedUpdate(identity.Key, pb.Envelope_UPDATE_STATUS, s))
		})
		defer o.updates.OnProgress(nil)
		// 认证期间后台下载仍在推进，订阅后补发一次快照以免漏掉就绪事件。
		l.send(l.signedUpdate(identity.Key, pb.Envelope_UPDATE_STATUS, o.updates.Status()))
	}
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
			if !supported {
				return true, ErrInput
			}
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

func (c *providerCache) execute(parent context.Context, t *pb.Task, config *pb.ChannelConfig, current func() bool) *pb.Result {
	r, duration, ok := c.deliver(parent, invocation{
		timeout: t.TimeoutMs, deadline: time.UnixMilli(t.DeadlineMs), proxy: t.Proxy, private: t.PrivateTargets,
		provider: config.Provider, config: config.Config, secrets: config.Secrets, payload: t.Payload,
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
	timeout         int64
	deadline        time.Time
	proxy, provider string
	private         bool
	config, payload []byte
	secrets         map[string]string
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
	p, err := c.provider(builtin.RegistryOptions{AllowPrivateWebhookTargets: t.private, UseOutboundProxy: t.proxy != "", OutboundProxyURL: t.proxy}, t.provider)
	if err != nil {
		return fail, 0, true
	}
	conf, err := p.DecodeConfig(t.config, t.secrets)
	if err != nil || p.ValidateConfig(ctx, conf) != nil {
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
