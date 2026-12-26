package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/storage/sqlite"
)

type countedTokenStore struct {
	sqlite.AuthStore
	loads, touches int
}

func (s *countedTokenStore) LoadEnabledAPITokens(ctx context.Context) ([]auth.APIToken, error) {
	s.loads++
	return s.AuthStore.LoadEnabledAPITokens(ctx)
}

func (s *countedTokenStore) TouchAPIToken(ctx context.Context, id string, at time.Time) error {
	s.touches++
	return s.AuthStore.TouchAPIToken(ctx, id, at)
}

func TestAPITokenRestartAndLookupWithoutReads(t *testing.T) {
	s, db, clock := newService(t)
	ctx := t.Context()
	const send = "messages:send"
	create := func(name string, enabled bool, expiry *time.Time) (auth.APIToken, string) {
		t.Helper()
		item, token, err := s.CreateAPITokenWithOptions(ctx, auth.Session{}, auth.APITokenOptions{
			Name: name, Enabled: enabled, Scopes: []string{send}, ExpiresAt: expiry, RatePerSecond: 5, Burst: 10,
		}, auth.Client{})
		if err != nil {
			t.Fatal(err)
		}
		return item, token
	}
	_, valid := create("valid", true, nil)
	_, disabled := create("disabled", false, nil)
	expiry := clock.Now().Add(time.Minute)
	_, expiring := create("expiring", true, &expiry)
	item, revoked := create("revoked", true, nil)
	if _, err := s.RevokeAPIToken(ctx, auth.Session{}, item.ID, auth.Client{}); err != nil {
		t.Fatal(err)
	}

	store := &countedTokenStore{AuthStore: sqlite.AuthStore{DB: db}}
	restarted, err := auth.NewService(ctx, store, clock, &sequenceIDs{})
	if err != nil {
		t.Fatal(err)
	}
	// 关闭读连接池，既验证正常鉴权不依赖读库，也防止未命中时回源。
	if err := db.Read.Close(); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		if _, err := restarted.AuthenticateAPIToken(ctx, valid, send); err != nil {
			t.Fatal(err)
		}
	}
	clock.Advance(time.Minute)
	for _, value := range []string{disabled, revoked, expiring, "nr_live_unknown"} {
		if _, err := restarted.AuthenticateAPIToken(ctx, value, send); !errors.Is(err, auth.ErrTokenInvalid) {
			t.Fatalf("invalid token accepted: %v", err)
		}
	}
	if _, err := restarted.AuthenticateAPIToken(ctx, valid, "messages:read:self"); !errors.Is(err, auth.ErrScope) {
		t.Fatalf("missing scope: %v", err)
	}
	if _, err := restarted.AuthenticateAPIToken(ctx, valid, send); err != nil {
		t.Fatal(err)
	}
	if store.loads != 1 || store.touches != 2 {
		t.Fatalf("loads=%d touches=%d", store.loads, store.touches)
	}
}

func TestAPITokenEditsAndRotation(t *testing.T) {
	s, _, clock := newService(t)
	ctx := t.Context()
	actor, client := auth.Session{}, auth.Client{}
	const send, read = "messages:send", "messages:read:self"
	expiry := clock.Now().Add(time.Hour)
	item, value, err := s.CreateAPIToken(ctx, actor, "original", []string{send}, &expiry, client)
	if err != nil {
		t.Fatal(err)
	}
	check := func(token, scope string, want error) auth.TokenMetadata {
		t.Helper()
		got, err := s.AuthenticateAPIToken(ctx, token, scope)
		if !errors.Is(err, want) {
			t.Fatalf("scope %s: got %v, want %v", scope, err, want)
		}
		return got
	}
	save := func() {
		t.Helper()
		if err := s.UpdateAPIToken(ctx, actor, item, client); err != nil {
			t.Fatal(err)
		}
	}

	old := check(value, send, nil)
	item.Hash = nil // 管理端提交编辑时只携带 ID 和可编辑字段。
	item.Name, item.Scopes = "edited", []string{read}
	item.DefaultRouteKey, item.RejectIfNoRoute = "ops", true
	item.RatePerSecond, item.Burst = 2.5, 7
	early := clock.Now().Add(time.Minute)
	item.ExpiresAt = &early
	save()
	check(value, send, auth.ErrScope)
	got := check(value, read, nil)
	if got.Name != "edited" || got.DefaultRouteKey != "ops" || !got.RejectIfNoRoute || got.RatePerSecond != 2.5 || got.Burst != 7 {
		t.Fatalf("metadata after edit: %+v", got)
	}
	if !old.HasScope(send) || old.HasScope(read) {
		t.Fatal("edit modified an in-flight request")
	}
	clock.Advance(time.Minute)
	check(value, read, auth.ErrTokenInvalid)
	item.ExpiresAt = &expiry
	save()
	check(value, read, nil)
	item.ExpiresAt = nil
	save()
	clock.Advance(time.Hour)
	check(value, read, nil)

	item.Enabled = false
	save()
	check(value, read, auth.ErrTokenInvalid)
	rotated, _, err := s.RotateAPIToken(ctx, actor, item.ID, client)
	if err != nil {
		t.Fatal(err)
	}
	check(rotated, read, auth.ErrTokenInvalid)
	item.Enabled = true
	save()
	check(value, read, auth.ErrTokenInvalid)
	check(rotated, read, nil)
	next, _, err := s.RotateAPIToken(ctx, actor, item.ID, client)
	if err != nil {
		t.Fatal(err)
	}
	check(rotated, read, auth.ErrTokenInvalid)
	check(next, read, nil)
	check(next, send, auth.ErrScope)
}

func TestAPITokenSnapshotFailure(t *testing.T) {
	s, db, clock := newService(t)
	ctx := t.Context()
	item, token, err := s.CreateAPIToken(ctx, auth.Session{}, "before", []string{"messages:send"}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	// 合法 JSON 但不是权限列表，模拟事务写入后读取鉴权数据失败。
	if _, err := db.Write.Exec(`CREATE TRIGGER bad_meta AFTER UPDATE OF name,token_hash ON api_tokens
		BEGIN UPDATE api_tokens SET scopes_json='{}' WHERE id=NEW.id; END`); err != nil {
		t.Fatal(err)
	}
	item.Name = "after"
	if err := s.UpdateAPIToken(ctx, auth.Session{}, item, auth.Client{}); err == nil {
		t.Fatal("accepted malformed update")
	}
	if _, _, err := s.RotateAPIToken(ctx, auth.Session{}, item.ID, auth.Client{}); err == nil {
		t.Fatal("accepted malformed rotation")
	}
	restart := func() (*auth.Service, error) {
		return auth.NewService(ctx, sqlite.AuthStore{DB: db}, clock, &sequenceIDs{})
	}
	restarted, err := restart()
	if err != nil {
		t.Fatal(err)
	}
	for _, service := range []*auth.Service{s, restarted} {
		if got, err := service.AuthenticateAPIToken(ctx, token, "messages:send"); err != nil || got.Name != "before" {
			t.Fatalf("lost original token: %+v, %v", got, err)
		}
	}
	if _, err := db.Write.Exec(`UPDATE api_tokens SET scopes_json='{}'`); err != nil {
		t.Fatal(err)
	}
	if service, err := restart(); err == nil || service != nil {
		t.Fatal("started with incomplete token data")
	}
}

func TestAPITokenConcurrentChanges(t *testing.T) {
	s, _, _ := newService(t)
	ctx := t.Context()
	const send, read = "messages:send", "messages:read:self"
	item, value, err := s.CreateAPIToken(ctx, auth.Session{}, send, []string{send}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	var readers sync.WaitGroup
	done := make(chan struct{})
	defer func() { close(done); readers.Wait() }()
	for range 3 {
		readers.Go(func() {
			for {
				select {
				case <-done:
					return
				default:
				}
				got, err := s.AuthenticateAPIToken(ctx, value)
				if errors.Is(err, auth.ErrTokenInvalid) {
					return
				}
				if err != nil || !got.HasScope(got.Name) || got.HasScope(send) == got.HasScope(read) {
					t.Errorf("inconsistent snapshot: %+v, %v", got, err)
					return
				}
			}
		})
	}
	var writers sync.WaitGroup
	for i := range 12 {
		edit := item
		if i%2 == 0 {
			edit.Name, edit.Scopes = read, []string{read}
		}
		writers.Go(func() {
			if err := s.UpdateAPIToken(ctx, auth.Session{}, edit, auth.Client{}); err != nil {
				t.Error(err)
			}
		})
	}
	rotated, _, err := s.RotateAPIToken(ctx, auth.Session{}, item.ID, auth.Client{})
	writers.Wait()
	if err != nil {
		t.Fatal(err)
	}
	items, err := s.ListAPITokens(ctx)
	if err != nil || len(items) != 1 {
		t.Fatalf("tokens=%d err=%v", len(items), err)
	}
	if got, err := s.AuthenticateAPIToken(ctx, rotated, items[0].Scopes...); err != nil || got.Name != items[0].Name {
		t.Fatalf("last committed update not visible: %+v, %v", got, err)
	}
	writers.Go(func() {
		if err := s.UpdateAPIToken(ctx, auth.Session{}, item, auth.Client{}); err != nil && !errors.Is(err, auth.ErrNotFound) {
			t.Error(err)
		}
	})
	_, err = s.RevokeAPIToken(ctx, auth.Session{}, item.ID, auth.Client{})
	writers.Wait()
	if err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{value, rotated} {
		if _, err := s.AuthenticateAPIToken(ctx, token); !errors.Is(err, auth.ErrTokenInvalid) {
			t.Fatalf("token restored after revoke: %v", err)
		}
	}
}
