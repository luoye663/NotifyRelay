package auth

import (
	"crypto/sha256"
	"sync"
	"sync/atomic"
	"time"
)

var scopeBits = map[string]uint32{
	"messages:send":                   1 << 0,
	"messages:read:self":              1 << 1,
	"messages:send:direct":            1 << 2,
	"messages:send:routes-and-direct": 1 << 3,
}

// TokenMetadata 按值传给请求和接入队列。共享的权限和白名单只允许通过方法读取。
type TokenMetadata struct {
	ID, Name        string
	DefaultRouteKey string
	RejectIfNoRoute bool
	RatePerSecond   float64
	Burst           int
	expiresAt       *time.Time
	scopes          uint32
	allowed         map[string]struct{}
}

func (t APIToken) Metadata() TokenMetadata {
	m := TokenMetadata{
		ID: t.ID, Name: t.Name, DefaultRouteKey: t.DefaultRouteKey,
		RejectIfNoRoute: t.RejectIfNoRoute, RatePerSecond: t.RatePerSecond, Burst: t.Burst,
	}
	if t.ExpiresAt != nil {
		expiry := *t.ExpiresAt
		m.expiresAt = &expiry
	}
	for _, scope := range t.Scopes {
		m.scopes |= scopeBits[scope]
	}
	if len(t.AllowedChannelIDs) > 0 {
		m.allowed = make(map[string]struct{}, len(t.AllowedChannelIDs))
		for _, id := range t.AllowedChannelIDs {
			m.allowed[id] = struct{}{}
		}
	}
	return m
}

func (m TokenMetadata) HasScope(scope string) bool {
	return m.scopes&scopeBits[scope] != 0
}

func (m TokenMetadata) AllowsChannel(id string) bool {
	_, ok := m.allowed[id]
	return ok
}

// 只有解析通道短 ID 时才需要以列表形式查询当前生效的映射。
func (m TokenMetadata) AllowedChannelIDs() []string {
	ids := make([]string, 0, len(m.allowed))
	for id := range m.allowed {
		ids = append(ids, id)
	}
	return ids
}

type tokenSnapshot map[[sha256.Size]byte]*TokenMetadata

type tokenRegistry struct {
	// 写锁覆盖数据库事务和快照发布，避免较早提交的变更覆盖较新的权限。
	mu       sync.Mutex
	snapshot atomic.Pointer[tokenSnapshot]
}

func (r *tokenRegistry) init(items []APIToken) {
	next := make(tokenSnapshot, len(items))
	for _, item := range items {
		next.add(item)
	}
	r.snapshot.Store(&next)
}

func (s tokenSnapshot) add(item APIToken) {
	if item.Enabled && item.RevokedAt == nil {
		m := item.Metadata()
		s[[sha256.Size]byte(item.Hash)] = &m
	}
}

// 持有写锁且事务提交成功后调用。按稳定的 ID 移除旧项，轮换时新旧哈希一次切换。
func (r *tokenRegistry) replace(item APIToken) {
	old := *r.snapshot.Load()
	next := make(tokenSnapshot, len(old)+1)
	for hash, m := range old {
		if m.ID != item.ID {
			next[hash] = m
		}
	}
	next.add(item)
	r.snapshot.Store(&next)
}
