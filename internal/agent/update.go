package agent

import (
	"crypto/mldsa"
	"crypto/rand"
	"encoding/json"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/agent/pb"
	"github.com/luoye663/NotifyRelay/internal/buildinfo"
	"github.com/luoye663/NotifyRelay/internal/update"
)

type command struct {
	Node, Action, Target, Task, Proxy string
	Expires                           int64
	Sequence                          uint64
}

// 绑定已签名的认证挑战，避免关闭内层 TLS 时中间代理伪造控制指令或跨会话重放。
func (l *link) signedUpdate(key *mldsa.PrivateKey, kind pb.Envelope_Kind, value any) (*pb.Envelope, error) {
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	sig, err := key.Sign(nil, l.updateProof(data), &mldsa.Options{Context: protocol + "/update/" + kind.String()})
	if err != nil {
		return nil, err
	}
	return &pb.Envelope{Kind: kind, Data: data, Signature: sig}, nil
}

func (l *link) updateProof(data []byte) []byte {
	b := make([]byte, 0, len(l.challenge)+len(data))
	return append(append(b, l.challenge...), data...)
}

func (l *link) verifyUpdate(m *pb.Envelope, v any) bool {
	return len(m.Data) <= 32<<10 && l.remoteKey != nil &&
		mldsa.Verify(l.remoteKey, l.updateProof(m.Data), m.Signature, &mldsa.Options{Context: protocol + "/update/" + m.Kind.String()}) == nil && json.Unmarshal(m.Data, v) == nil
}

func (l *link) sendStatus(key *mldsa.PrivateKey, s update.Status) {
	state, err := l.signedUpdate(key, pb.Envelope_UPDATE_STATUS, s)
	if err != nil || !l.send(state) {
		l.cancel()
	}
}

func (h *Hub) SetUpdateReporter(report func(string, update.Progress)) { h.reportUpdate = report }

func (h *Hub) Pause(pause bool) {
	h.mu.Lock()
	h.paused = pause
	h.mu.Unlock()
	if !pause {
		h.wake()
	}
}

func (h *Hub) updateLocked(p *peer) update.Status {
	s := update.Status{Disabled: "Upgrade this agent manually to a version that supports online updates"}
	if p.updates != nil {
		s = *p.updates
	}
	s.Current, s.Latest = p.version, buildinfo.Version
	s.Available = update.Newer(s.Latest, p.version)
	if p.drainingUpdate {
		s.Stage = "draining"
	}
	return s
}

func (h *Hub) UpdateStatus(id string) (update.Status, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.peers[id]
	if p == nil || !p.ready || p.embedded != nil {
		return update.Status{}, errors.New("Select an online standalone agent")
	}
	return h.updateLocked(p), nil
}

func (h *Hub) receiveUpdate(p *peer, m *pb.Envelope) bool {
	var s update.Status
	if !p.verifyUpdate(m, &s) || s.Current != p.version {
		return false
	}
	h.mu.Lock()
	if h.peers[p.node.ID] != p {
		h.mu.Unlock()
		return false
	}
	p.updates = &s
	id := p.node.ID
	resume := p.drainingUpdate && m.Kind == pb.Envelope_UPDATE_STATUS && s.Stage != "restarting"
	if resume {
		p.drainingUpdate = false
	}
	h.mu.Unlock()
	if resume {
		h.wake()
	}
	h.publishUpdate(id, s.Progress)
	return true
}

func (h *Hub) publishUpdate(id string, p update.Progress) {
	if h.reportUpdate != nil {
		h.reportUpdate(id, p)
	}
}

func (h *Hub) Update(id, action, target, task string) error {
	h.mu.Lock()
	p := h.peers[id]
	if p == nil || !p.ready || p.embedded != nil || p.updates == nil || p.updates.Disabled != "" || p.drainingUpdate || h.paused {
		h.mu.Unlock()
		return errors.New("Agent is offline, updating, or does not support updates")
	}
	s := h.updateLocked(p)
	if action != "cancel" && (!s.Available || target != s.Latest) || action != "download" && (task == "" || task != s.Task) {
		h.mu.Unlock()
		return errors.New("Update target changed. Refresh the agent status")
	}
	p.sequence++
	c := command{Action: action, Task: task, Target: target, Node: id, Sequence: p.sequence}
	switch action {
	case "download":
		c.Task = rand.Text()
		c.Proxy = p.effectiveProxy(h.global)
	case "restart":
		if s.Stage != "ready" || s.Target != target {
			h.mu.Unlock()
			return errors.New("Agent verification is incomplete")
		}
		p.drainingUpdate = true
		h.mu.Unlock()
		go h.drainUpdate(p, c)
		return nil
	case "cancel":
	default:
		h.mu.Unlock()
		return ErrInput
	}
	h.mu.Unlock()
	return h.sendUpdate(p, c)
}

func (h *Hub) sendUpdate(p *peer, c command) error {
	c.Expires = time.Now().Add(time.Minute).Unix()
	frame, err := p.signedUpdate(h.signer, pb.Envelope_UPDATE_COMMAND, c)
	if err != nil {
		p.cancel()
		return err
	}
	if !p.send(frame) {
		return errors.New("Agent disconnected")
	}
	return nil
}

func (h *Hub) drainUpdate(p *peer, c command) {
	// 暂停调度只影响当前会话，保留管理员设置的维护模式。
	deadline := time.Now().Add(120 * time.Second)
	ticker := time.NewTicker(200 * time.Millisecond)
	defer ticker.Stop()
	sent := false
	for {
		select {
		case <-p.Done():
			return
		case <-ticker.C:
		}
		h.mu.Lock()
		if h.peers[c.Node] != p || !p.drainingUpdate {
			h.mu.Unlock()
			return
		}
		if time.Now().After(deadline) {
			p.drainingUpdate = false
			p.updates.Error = "Agent confirmation timed out. Scheduling resumed"
			progress := p.updates.Progress
			h.mu.Unlock()
			h.publishUpdate(c.Node, progress)
			h.wake()
			return
		}
		empty := p.used == 0 && len(p.results) == 0
		h.mu.Unlock()
		if empty && !sent {
			if h.sendUpdate(p, c) != nil {
				return
			}
			sent = true
		}
	}
}

func (l *link) applyUpdate(id identity, m *pb.Envelope, seq *uint64, master string, active map[string]int64, manager *update.Manager) error {
	var c command
	if !l.verifyUpdate(m, &c) || c.Node != id.Node || c.Sequence <= *seq || c.Expires < time.Now().Unix() || c.Action != "cancel" && c.Target != master {
		return ErrInput
	}
	*seq = c.Sequence
	var err error
	for id, deadline := range active {
		if deadline <= time.Now().UnixMilli() {
			delete(active, id)
		}
	}
	if c.Action == "restart" && len(active) > 0 {
		err = errors.New("Some deliveries are still unconfirmed. Try again later")
	} else {
		err = manager.Action(c.Action, c.Target, c.Task, c.Proxy)
	}
	if err != nil {
		s := manager.Status()
		s.Error = err.Error()
		l.sendStatus(id.Key, s)
	} else if c.Action == "restart" {
		return update.ErrRestart
	}
	return nil
}
