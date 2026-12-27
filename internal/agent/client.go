package agent

import (
	"bytes"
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
	"sync"
	"time"

	"github.com/coder/websocket"
	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/providers/builtin"
	"github.com/luoye663/NotifyRelay/internal/push"
)

type Options struct {
	Master, Dir, Code string
	Push              push.Options
	Client            *http.Client
}

// 同一次接入的重试始终使用同一令牌，即使主节点已消费接入码但 WELCOME 丢失。
// 重新发码则轮换令牌，避免已经泄露的旧凭据随节点重新上线而恢复有效。
func longToken(path, code string) (string, error) {
	var identity struct {
		Token    string `json:"token"`
		JoinHash []byte `json:"join_hash"`
	}
	if code != "" && len(code) != 52 {
		return "", errors.New("invalid AGENT_JOIN_CODE")
	}
	raw, err := os.ReadFile(path)
	if err == nil {
		if json.Unmarshal(raw, &identity) != nil || len(identity.Token) != 52 {
			return "", errors.New("invalid agent token file")
		}
		if code == "" || bytes.Equal(identity.JoinHash, hash(code)) {
			return identity.Token, nil
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	} else if code == "" {
		return "", errors.New("first registration requires AGENT_JOIN_CODE from the admin console")
	}
	identity.Token = rand.Text() + rand.Text()
	identity.JoinHash = hash(code)
	f, err := os.CreateTemp(filepath.Dir(path), "agent.token-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if err = errors.Join(json.NewEncoder(f).Encode(identity), f.Sync(), f.Close()); err != nil {
		return "", err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return "", err
	}
	return identity.Token, nil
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
	token, err := longToken(filepath.Join(o.Dir, "agent.token"), o.Code)
	if err != nil {
		return err
	}
	delay := time.Second
	useCode := o.Code != ""
	for ctx.Err() == nil {
		credential := token
		if useCode {
			credential = o.Code
		}
		dial.HTTPHeader = http.Header{"Authorization": {"Bearer " + credential}}
		attempt, stop := context.WithTimeout(ctx, 10*time.Second)
		c, _, err := websocket.Dial(attempt, target, dial)
		stop()
		if err == nil {
			active, runErr := o.serve(ctx, c, token, log)
			c.CloseNow()
			if active {
				delay = time.Second
				useCode = false
				o.Code = ""
			} else if o.Code != "" {
				useCode = !useCode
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

func (o Options) serve(ctx context.Context, c *websocket.Conn, token string, log *slog.Logger) (bool, error) {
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
	if err = l.write(&pb.Envelope{Kind: pb.Envelope_HELLO, Token: token, Spki: pin, Version: buildinfo.Version}); err != nil {
		return false, err
	}
	auth, stop := context.WithTimeout(ctx, 10*time.Second)
	m, err := l.read(auth)
	stop()
	var node Node
	if err != nil || m.Kind != pb.Envelope_WELCOME || json.Unmarshal(m.Data, &node) != nil || !node.valid() {
		return false, errors.New("registration or authentication failed")
	}
	configure := func(enabled bool) *pb.Envelope {
		ack := &pb.Envelope{Kind: pb.Envelope_CONFIG_ACK, PushEnabled: node.Push && enabled}
		if node.Push {
			start, e := edge.PrepareRoutes(enabled, node.Routes())
			if e != nil {
				ack.Error = "listen"
				log.Error("push listener failed", "error", e)
			} else {
				start(true)
			}
		}
		return ack
	}
	ack := configure(m.PushEnabled)
	if err = l.write(ack); err != nil {
		return true, err
	}
	l.start()
	log.Info("agent connected", "node", node.ID, "delivery", node.Delivery, "push", node.Push && m.PushEnabled && ack.Error == "")
	var wg sync.WaitGroup
	defer func() { l.cancel(); wg.Wait() }()
	active := map[string]int64{}
	cache := &providerCache{}
	for {
		m, err = l.read(l)
		if err != nil {
			return true, err
		}
		switch m.Kind {
		case pb.Envelope_CONFIG:
			l.send(configure(m.PushEnabled))
		case pb.Envelope_TASK:
			if !node.Delivery || m.Task == nil || m.Id == "" || m.Task.Provider == "notifyrelay" {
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
				result := cache.execute(l, v.Task)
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

func (c *providerCache) provider(task *pb.Task) (providers.Provider, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	opt := builtin.RegistryOptions{AllowPrivateWebhookTargets: task.PrivateTargets, UseOutboundProxy: task.Proxy != "", OutboundProxyURL: task.Proxy}
	if c.registry == nil || c.options != opt {
		r, e := builtin.NewRegistryWithOptions(opt)
		if e != nil {
			return nil, e
		}
		c.registry, c.options = r, opt
	}
	return c.registry.Provider(task.Provider)
}

func (c *providerCache) execute(parent context.Context, t *pb.Task) *pb.Result {
	fail := &pb.Result{Code: "CONFIG_INVALID", Error: "agent configuration invalid"}
	if t.TimeoutMs <= 0 || t.TimeoutMs > 120000 {
		return fail
	}
	remaining := time.Until(time.UnixMilli(t.DeadlineMs))
	if remaining <= 0 {
		return &pb.Result{Code: "TIMEOUT", Retryable: true, Error: "lease expired"}
	}
	ctx, stop := context.WithTimeout(parent, min(remaining, time.Duration(t.TimeoutMs)*time.Millisecond))
	defer stop()
	p, err := c.provider(t)
	if err != nil {
		return fail
	}
	conf, err := p.DecodeConfig(t.Config, t.Secrets)
	if err != nil || p.ValidateConfig(ctx, conf) != nil {
		return fail
	}
	var payload any
	if json.Unmarshal(t.Payload, &payload) != nil {
		return &pb.Result{Code: "PAYLOAD_INVALID", Error: "invalid payload"}
	}
	now := time.Now()
	r := p.Send(ctx, conf, providers.RenderedPayload{Value: payload})
	out := &pb.Result{DurationMs: time.Since(now).Milliseconds(), Success: r.Success, Retryable: r.Retryable, RetryAfterMs: r.RetryAfter.Milliseconds(), Status: int32(r.HTTPStatus), Code: r.ProviderCode, MessageId: r.ProviderMessageID, Excerpt: r.ResponseExcerpt}
	if r.Err != nil {
		out.Error = r.Err.Error()
	}
	return out
}
