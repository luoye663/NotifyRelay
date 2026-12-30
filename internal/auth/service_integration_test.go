package auth_test

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/storage"
	"github.com/luoye663/NotifyRelay/internal/testdb"
)

type mutableClock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *mutableClock) Now() time.Time { c.mu.Lock(); defer c.mu.Unlock(); return c.now }
func (c *mutableClock) Advance(value time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(value)
	c.mu.Unlock()
}

type sequenceIDs struct {
	mu   sync.Mutex
	next int
}

func (g *sequenceIDs) New() (string, error) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.next++
	return fmt.Sprintf("id-%03d", g.next), nil
}

func newService(t testing.TB, capacity ...int) (*auth.Service, *storage.Database, *mutableClock) {
	t.Helper()
	database, err := storage.OpenWith(context.Background(), t.TempDir(), testdb.Options(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = database.Close() })
	clock := &mutableClock{now: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
	service, err := auth.NewService(t.Context(), storage.AuthStore{DB: database}, clock, &sequenceIDs{}, capacity...)
	if err != nil {
		t.Fatal(err)
	}
	return service, database, clock
}

func BenchmarkAuthenticateAPIToken(b *testing.B) {
	service, _, _ := newService(b)
	ctx := b.Context()
	_, token, err := service.CreateAPIToken(ctx, auth.Session{}, "benchmark", []string{"messages:send", "messages:read:self"}, nil, auth.Client{})
	if err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name, value, scope string
		want               error
	}{
		{"valid", token, "messages:send", nil},
		{"unknown", "nr_live_" + strings.Repeat("x", 43), "messages:send", auth.ErrTokenInvalid},
		{"denied", token, "messages:send:direct", auth.ErrScope},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				if _, err := service.AuthenticateAPIToken(ctx, tc.value, tc.scope); err != tc.want {
					b.Fatalf("got %v, want %v", err, tc.want)
				}
			}
		})
	}
}

func TestReauthIsSessionBoundSingleUseAndExpires(t *testing.T) {
	service, _, currentClock := newService(t)
	ctx := context.Background()
	_, first, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := service.Login(ctx, "admin", "correct horse battery", auth.Client{IPAddress: "127.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	token, err := service.Reauthenticate(ctx, first.Session, "correct horse battery", auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if service.ConsumeReauth(second.Session, token) {
		t.Fatal("token crossed sessions")
	}
	// A failed cross-session consume also consumes the bearer value.
	if service.ConsumeReauth(first.Session, token) {
		t.Fatal("token was reusable")
	}
	token, err = service.Reauthenticate(ctx, first.Session, "correct horse battery", auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	currentClock.Advance(5*time.Minute + time.Millisecond)
	if service.ConsumeReauth(first.Session, token) {
		t.Fatal("expired token accepted")
	}
}

func TestSetupOnlyOnceAndDatabaseStoresHashes(t *testing.T) {
	service, database, _ := newService(t)
	ctx := context.Background()
	password := "correct horse battery"
	user, credentials, err := service.Setup(ctx, "admin", password, auth.Client{IPAddress: "127.0.0.1", RequestID: "setup-request"})
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := service.Setup(ctx, "other", "another correct password", auth.Client{}); !errors.Is(err, auth.ErrSetupComplete) {
		t.Fatalf("second Setup() error = %v", err)
	}
	var passwordHash string
	var tokenHash, csrfHash []byte
	if err := database.Read.QueryRow(`SELECT u.password_hash,s.token_hash,s.csrf_token_hash FROM admin_users u JOIN admin_sessions s ON s.user_id=u.id WHERE u.id=?`, user.ID).Scan(&passwordHash, &tokenHash, &csrfHash); err != nil {
		t.Fatal(err)
	}
	if passwordHash == password || string(tokenHash) == credentials.SessionToken || string(csrfHash) == credentials.CSRFToken {
		t.Fatal("database contains a plaintext credential")
	}
	if !auth.VerifyCSRF(credentials.Session, credentials.CSRFToken) || auth.VerifyCSRF(credentials.Session, "wrong") {
		t.Fatal("CSRF binding validation is incorrect")
	}
	var action string
	if err := database.Read.QueryRow("SELECT action FROM audit_logs WHERE request_id=?", "setup-request").Scan(&action); err != nil || action != "auth.setup" {
		t.Fatalf("setup audit = %q, %v", action, err)
	}
}

func TestLoginFailureLockAndSuccessReset(t *testing.T) {
	service, database, clock := newService(t)
	ctx := context.Background()
	_, _, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	client := auth.Client{IPAddress: "192.0.2.10", RequestID: "login-failure"}
	for attempt := 1; attempt <= 4; attempt++ {
		_, _, err = service.Login(ctx, "admin", "wrong password value", client)
		if !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d error = %v", attempt, err)
		}
	}
	_, _, err = service.Login(ctx, "admin", "wrong password value", client)
	if !errors.Is(err, auth.ErrLoginLocked) {
		t.Fatalf("fifth attempt error = %v", err)
	}
	_, _, err = service.Login(ctx, "admin", "correct horse battery", client)
	if !errors.Is(err, auth.ErrLoginLocked) {
		t.Fatalf("locked correct login error = %v", err)
	}
	clock.Advance(5*time.Minute + time.Second)
	if _, _, err = service.Login(ctx, "admin", "correct horse battery", client); err != nil {
		t.Fatalf("post-lock Login() error = %v", err)
	}
	var count int
	var locked sql.NullInt64
	if err := database.Read.QueryRow("SELECT failed_login_count,locked_until_ms FROM admin_users WHERE username=?", "admin").Scan(&count, &locked); err != nil {
		t.Fatal(err)
	}
	if count != 0 || locked.Valid {
		t.Fatalf("success did not reset failures: count=%d locked=%v", count, locked)
	}
}

func TestLoginFailuresLockIPAcrossUsernames(t *testing.T) {
	service, _, _ := newService(t)
	ctx := context.Background()
	if _, _, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{}); err != nil {
		t.Fatal(err)
	}
	client := auth.Client{IPAddress: "192.0.2.20"}
	for attempt := 1; attempt <= 5; attempt++ {
		_, _, err := service.Login(ctx, fmt.Sprintf("unknown-%d", attempt), "wrong password value", client)
		if attempt < 5 && !errors.Is(err, auth.ErrInvalidCredentials) {
			t.Fatalf("attempt %d error = %v", attempt, err)
		}
		if attempt == 5 && !errors.Is(err, auth.ErrLoginLocked) {
			t.Fatalf("fifth IP attempt error = %v", err)
		}
	}
	if _, _, err := service.Login(ctx, "admin", "correct horse battery", client); !errors.Is(err, auth.ErrLoginLocked) {
		t.Fatalf("IP lock did not apply across usernames: %v", err)
	}
}

func TestFailureCapacityFailsClosedAcrossAuthenticationPaths(t *testing.T) {
	ctx := context.Background()

	login, _, loginClock := newService(t, 2)
	if _, _, err := login.Login(ctx, "first-unknown", "wrong password value", auth.Client{IPAddress: "192.0.2.1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("first login failure=%v", err)
	}
	for _, username := range []string{"second-unknown", "FIRST-UNKNOWN"} {
		if _, _, err := login.Login(ctx, username, "wrong password value", auth.Client{IPAddress: "192.0.2.2"}); !errors.Is(err, auth.ErrLoginLocked) {
			t.Fatalf("capacity login %q did not fail closed: %v", username, err)
		}
	}
	loginClock.Advance(5*time.Minute + time.Second)
	if _, _, err := login.Login(ctx, "after-cleanup", "wrong password value", auth.Client{IPAddress: "192.0.2.7"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("capacity did not recover after stale window: %v", err)
	}

	setup, _, _ := newService(t, 2)
	if _, _, err := setup.Setup(ctx, "first-admin", "short", auth.Client{IPAddress: "192.0.2.3"}); err == nil || errors.Is(err, auth.ErrLoginLocked) {
		t.Fatalf("first setup validation failure=%v", err)
	}
	if _, _, err := setup.Setup(ctx, "second-admin", "correct horse battery", auth.Client{IPAddress: "192.0.2.4"}); !errors.Is(err, auth.ErrLoginLocked) {
		t.Fatalf("capacity setup did not fail closed: %v", err)
	}

	reauth, _, _ := newService(t, 2)
	_, credentials, err := reauth.Setup(ctx, "admin", "correct horse battery", auth.Client{IPAddress: "192.0.2.5"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := reauth.Reauthenticate(ctx, credentials.Session, "wrong password value", auth.Client{IPAddress: "192.0.2.5"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("first reauth failure=%v", err)
	}
	for _, ip := range []string{"192.0.2.6", "192.0.2.5"} {
		if _, err := reauth.Reauthenticate(ctx, credentials.Session, "wrong password value", auth.Client{IPAddress: ip}); !errors.Is(err, auth.ErrLoginLocked) {
			t.Fatalf("capacity reauth for %s did not fail closed: %v", ip, err)
		}
	}
}

func TestSessionIdleExpiration(t *testing.T) {
	service, _, clock := newService(t)
	ctx := context.Background()
	_, credentials, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AuthenticateSession(ctx, credentials.SessionToken); err != nil {
		t.Fatal(err)
	}
	clock.Advance(auth.SessionIdle + time.Second)
	if _, err := service.AuthenticateSession(ctx, credentials.SessionToken); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("expired session error = %v", err)
	}
}

func TestPasswordChangeRevokesOtherSessionsAndRotatesCSRF(t *testing.T) {
	service, _, _ := newService(t)
	ctx := context.Background()
	_, first, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	_, current, err := service.Login(ctx, "admin", "correct horse battery", auth.Client{IPAddress: "127.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}
	csrf, err := service.ChangePassword(ctx, current.Session, "correct horse battery", "new correct password", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.AuthenticateSession(ctx, first.SessionToken); !errors.Is(err, auth.ErrUnauthorized) {
		t.Fatalf("other session error = %v", err)
	}
	updated, err := service.AuthenticateSession(ctx, current.SessionToken)
	if err != nil || !auth.VerifyCSRF(updated, csrf) || auth.VerifyCSRF(updated, current.CSRFToken) {
		t.Fatalf("current session CSRF was not rotated: %v", err)
	}
	if _, _, err := service.Login(ctx, "admin", "correct horse battery", auth.Client{IPAddress: "127.0.0.3"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("old password login error = %v", err)
	}
	if _, _, err := service.Login(ctx, "admin", "new correct password", auth.Client{IPAddress: "127.0.0.3"}); err != nil {
		t.Fatalf("new password login error = %v", err)
	}
}

func TestAPITokenHashScopeRevocationAndExpiration(t *testing.T) {
	service, database, clock := newService(t)
	ctx := context.Background()
	_, credentials, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	expiry := clock.Now().Add(time.Hour)
	item, value, err := service.CreateAPIToken(ctx, credentials.Session, "automation", []string{"messages:send"}, &expiry, auth.Client{RequestID: "token-create"})
	if err != nil {
		t.Fatal(err)
	}
	var storedHash []byte
	var prefix string
	if err := database.Read.QueryRow("SELECT token_hash,token_prefix FROM api_tokens WHERE id=?", item.ID).Scan(&storedHash, &prefix); err != nil {
		t.Fatal(err)
	}
	if string(storedHash) == value || prefix == value {
		t.Fatal("database contains complete API token")
	}
	if _, err := service.AuthenticateAPIToken(ctx, value, "messages:send"); err != nil {
		t.Fatalf("AuthenticateAPIToken() error = %v", err)
	}
	if _, err := service.AuthenticateAPIToken(ctx, value, "messages:read:self"); !errors.Is(err, auth.ErrScope) {
		t.Fatalf("scope error = %v", err)
	}
	changed, err := service.RevokeAPIToken(ctx, credentials.Session, item.ID, auth.Client{})
	if err != nil || !changed {
		t.Fatalf("RevokeAPIToken() = %v, %v", changed, err)
	}
	if _, err := service.AuthenticateAPIToken(ctx, value, "messages:send"); !errors.Is(err, auth.ErrTokenInvalid) {
		t.Fatalf("revoked token error = %v", err)
	}
	laterExpiry := clock.Now().Add(time.Minute)
	_, later, err := service.CreateAPIToken(ctx, credentials.Session, "expiring", []string{"messages:send"}, &laterExpiry, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(time.Minute + time.Second)
	if _, err := service.AuthenticateAPIToken(ctx, later, "messages:send"); !errors.Is(err, auth.ErrTokenInvalid) {
		t.Fatalf("expired token error = %v", err)
	}
}

func TestDefaultRouteKeyCharacterLimit(t *testing.T) {
	service, _, _ := newService(t)
	_, credentials, err := service.Setup(t.Context(), "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	key := strings.Repeat("界", 256)
	item, value, err := service.CreateAPITokenWithOptions(t.Context(), credentials.Session, auth.APITokenOptions{
		Name: "unicode", Scopes: []string{"messages:send"}, Enabled: true, DefaultRouteKey: key, RatePerSecond: 10, Burst: 10,
	}, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if saved, err := service.AuthenticateAPIToken(t.Context(), value, "messages:send"); err != nil || saved.DefaultRouteKey != key {
		t.Fatalf("default route key round trip: %q, %v", saved.DefaultRouteKey, err)
	}
	item.DefaultRouteKey += "界"
	if err := service.UpdateAPIToken(t.Context(), credentials.Session, item, auth.Client{}); err == nil {
		t.Fatal("accepted 257 characters")
	}
}

func TestAPITokenScopeMiddleware(t *testing.T) {
	service, _, clock := newService(t)
	_, credentials, err := service.Setup(context.Background(), "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	expires := clock.Now().Add(time.Hour)
	_, value, err := service.CreateAPIToken(context.Background(), credentials.Session, "middleware", []string{"messages:send"}, &expires, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	handler := service.RequireAPIToken("messages:send")(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, ok := auth.APITokenFromContext(r.Context()); !ok {
			t.Error("API token missing from context")
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	request := httptest.NewRequest(http.MethodPost, "/messages", nil)
	request.Header.Set("Authorization", "Bearer "+value)
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusNoContent {
		t.Fatalf("scope middleware status = %d", recorder.Code)
	}
	denied := service.RequireAPIToken("messages:read:self")(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	recorder = httptest.NewRecorder()
	denied.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusForbidden {
		t.Fatalf("denied scope status = %d", recorder.Code)
	}
}

func TestDeleteRevokedAPITokenAfter24Hours(t *testing.T) {
	service, database, clock := newService(t)
	ctx := context.Background()
	_, credentials, err := service.Setup(ctx, "admin", "correct horse battery", auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := service.CreateAPIToken(ctx, credentials.Session, "cleanup-target", []string{"messages:send"}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	now := clock.Now().UnixMilli()
	if _, err := database.Write.ExecContext(ctx, `INSERT INTO messages(id,api_token_id,request_id,content,status,scheduled_at_ms,created_at_ms,updated_at_ms) VALUES('msg-1',?,'req-1','hello','routed',?,?,?)`, item.ID, now, now, now); err != nil {
		t.Fatal(err)
	}
	if err := service.DeleteAPIToken(ctx, credentials.Session, item.ID, auth.Client{}); !errors.Is(err, auth.ErrTokenNotRevoked) {
		t.Fatalf("delete active token err = %v, want ErrTokenNotRevoked", err)
	}
	if changed, err := service.RevokeAPIToken(ctx, credentials.Session, item.ID, auth.Client{}); err != nil || !changed {
		t.Fatalf("RevokeAPIToken() = %v, %v", changed, err)
	}
	clock.Advance(24*time.Hour - time.Second)
	if err := service.DeleteAPIToken(ctx, credentials.Session, item.ID, auth.Client{}); !errors.Is(err, auth.ErrTokenDeleteCooldown) {
		t.Fatalf("delete before 24h err = %v, want ErrTokenDeleteCooldown", err)
	}
	clock.Advance(time.Second)
	if err := service.DeleteAPIToken(ctx, credentials.Session, item.ID, auth.Client{RequestID: "token-delete"}); err != nil {
		t.Fatalf("delete after 24h err = %v", err)
	}
	if err := service.DeleteAPIToken(ctx, credentials.Session, item.ID, auth.Client{}); !errors.Is(err, auth.ErrNotFound) {
		t.Fatalf("delete already removed token err = %v, want ErrNotFound", err)
	}
	var tokenCount int
	if err := database.Read.QueryRowContext(ctx, `SELECT count(*) FROM api_tokens WHERE id=?`, item.ID).Scan(&tokenCount); err != nil || tokenCount != 0 {
		t.Fatalf("tokenCount=%d err=%v", tokenCount, err)
	}
	var messageTokenID *string
	if err := database.Read.QueryRowContext(ctx, `SELECT api_token_id FROM messages WHERE id='msg-1'`).Scan(&messageTokenID); err != nil || messageTokenID != nil {
		t.Fatalf("message api_token_id=%v err=%v", messageTokenID, err)
	}
	var auditCount int
	if err := database.Read.QueryRowContext(ctx, `SELECT count(*) FROM audit_logs WHERE action='api_token.delete' AND resource_id=?`, item.ID).Scan(&auditCount); err != nil || auditCount != 1 {
		t.Fatalf("auditCount=%d err=%v", auditCount, err)
	}
}

func TestTokenVaultUnlockRevealMultipleChangePasswordAndLock(t *testing.T) {
	service, database, clock := newService(t)
	service.SetTokenRevealTTL(func(context.Context) time.Duration { return 90 * time.Second })
	ctx := context.Background()
	oldPassword := "correct horse battery"
	newPassword := "fresh strong passphrase!"

	user, first, err := service.Setup(ctx, "admin", oldPassword, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	initialized, err := service.VaultInitialized(ctx, user.ID)
	if err != nil || !initialized {
		t.Fatalf("VaultInitialized() = %v, %v; want true", initialized, err)
	}
	_, second, err := service.Login(ctx, "admin", oldPassword, auth.Client{IPAddress: "127.0.0.2"})
	if err != nil {
		t.Fatal(err)
	}

	tok1, val1, err := service.CreateAPIToken(ctx, first.Session, "first", []string{"messages:send"}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	tok2, val2, err := service.CreateAPIToken(ctx, first.Session, "second", []string{"messages:send"}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if !tok1.Revealable || !tok2.Revealable {
		t.Fatalf("created tokens should be revealable: tok1=%v tok2=%v", tok1.Revealable, tok2.Revealable)
	}

	// Wrong password fails.
	if _, err := service.UnlockTokenVault(ctx, first.Session, "wrong password value", auth.Client{IPAddress: "127.0.0.1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("wrong password unlock err = %v", err)
	}

	// Unlock once, reveal multiple tokens within TTL.
	unlock, err := service.UnlockTokenVault(ctx, first.Session, oldPassword, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatalf("UnlockTokenVault() error = %v", err)
	}
	if unlock.TTLSeconds != 90 {
		t.Fatalf("unlock.TTLSeconds = %d, want 90", unlock.TTLSeconds)
	}

	rev1, err := service.RevealAPIToken(ctx, first.Session, unlock.GrantToken, tok1.ID, auth.Client{})
	if err != nil || rev1.Token != val1 {
		t.Fatalf("RevealAPIToken(tok1) = %+v, %v; want %q", rev1, err, val1)
	}
	rev2, err := service.RevealAPIToken(ctx, first.Session, unlock.GrantToken, tok2.ID, auth.Client{})
	if err != nil || rev2.Token != val2 {
		t.Fatalf("RevealAPIToken(tok2) = %+v, %v; want %q", rev2, err, val2)
	}

	// Cross-session grant rejected.
	if _, err := service.RevealAPIToken(ctx, second.Session, unlock.GrantToken, tok1.ID, auth.Client{}); !errors.Is(err, auth.ErrVaultLocked) {
		t.Fatalf("cross-session reveal err = %v, want ErrVaultLocked", err)
	}

	// Password change invalidates existing unlock grant but keeps existing tokens decryptable with new password.
	if _, err := service.ChangePassword(ctx, first.Session, oldPassword, newPassword, auth.Client{}); err != nil {
		t.Fatalf("ChangePassword() error = %v", err)
	}
	if _, err := service.RevealAPIToken(ctx, first.Session, unlock.GrantToken, tok1.ID, auth.Client{}); !errors.Is(err, auth.ErrVaultLocked) {
		t.Fatalf("reveal after password change with stale grant err = %v, want ErrVaultLocked", err)
	}
	if _, err := service.UnlockTokenVault(ctx, first.Session, oldPassword, auth.Client{IPAddress: "127.0.0.1"}); !errors.Is(err, auth.ErrInvalidCredentials) {
		t.Fatalf("unlock with old password err = %v, want ErrInvalidCredentials", err)
	}
	unlockNew, err := service.UnlockTokenVault(ctx, first.Session, newPassword, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatalf("unlock with new password error = %v", err)
	}
	rev1After, err := service.RevealAPIToken(ctx, first.Session, unlockNew.GrantToken, tok1.ID, auth.Client{})
	if err != nil || rev1After.Token != val1 {
		t.Fatalf("reveal tok1 after password change = %q, %v; want %q", rev1After.Token, err, val1)
	}
	rev2After, err := service.RevealAPIToken(ctx, first.Session, unlockNew.GrantToken, tok2.ID, auth.Client{})
	if err != nil || rev2After.Token != val2 {
		t.Fatalf("reveal tok2 after password change = %q, %v; want %q", rev2After.Token, err, val2)
	}

	// Rotating tok1 updates stored ciphertext and remains revealable with the same unlock grant.
	rotatedVal, rotatedRevealable, err := service.RotateAPIToken(ctx, first.Session, tok1.ID, auth.Client{})
	if err != nil || !rotatedRevealable {
		t.Fatalf("RotateAPIToken() revealable=%v err=%v", rotatedRevealable, err)
	}
	rev1Rotated, err := service.RevealAPIToken(ctx, first.Session, unlockNew.GrantToken, tok1.ID, auth.Client{})
	if err != nil || rev1Rotated.Token != rotatedVal {
		t.Fatalf("reveal rotated tok1 = %q, %v; want %q", rev1Rotated.Token, err, rotatedVal)
	}

	// Revoking tok2 wipes its encrypted secret.
	if changed, err := service.RevokeAPIToken(ctx, first.Session, tok2.ID, auth.Client{}); err != nil || !changed {
		t.Fatalf("RevokeAPIToken() = %v, %v", changed, err)
	}
	var secretCount int
	if err := database.Read.QueryRowContext(ctx, `SELECT count(*) FROM api_token_secrets WHERE token_id=?`, tok2.ID).Scan(&secretCount); err != nil || secretCount != 0 {
		t.Fatalf("revoked token secretCount=%d err=%v", secretCount, err)
	}
	if _, err := service.RevealAPIToken(ctx, first.Session, unlockNew.GrantToken, tok2.ID, auth.Client{}); !errors.Is(err, auth.ErrTokenSecretUnavailable) {
		t.Fatalf("reveal revoked tok2 err = %v, want ErrTokenSecretUnavailable", err)
	}

	// Explicit lock invalidates the grant immediately.
	if err := service.LockTokenVault(ctx, first.Session, unlockNew.GrantToken, auth.Client{}); err != nil {
		t.Fatalf("LockTokenVault() error = %v", err)
	}
	if _, err := service.RevealAPIToken(ctx, first.Session, unlockNew.GrantToken, tok1.ID, auth.Client{}); !errors.Is(err, auth.ErrVaultLocked) {
		t.Fatalf("reveal after lock err = %v, want ErrVaultLocked", err)
	}

	// Expiry invalidates the grant.
	unlockExp, err := service.UnlockTokenVault(ctx, first.Session, newPassword, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	clock.Advance(90*time.Second + time.Millisecond)
	if _, err := service.RevealAPIToken(ctx, first.Session, unlockExp.GrantToken, tok1.ID, auth.Client{}); !errors.Is(err, auth.ErrVaultLocked) {
		t.Fatalf("reveal after expiry err = %v, want ErrVaultLocked", err)
	}
}

func TestLegacyAdminWithoutVaultLazyInitializesOnLoginAndRotation(t *testing.T) {
	service, database, _ := newService(t)
	ctx := context.Background()
	password := "correct horse battery"

	user, first, err := service.Setup(ctx, "admin", password, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	// Simulate upgraded legacy database without a vault row.
	if _, err := database.Write.ExecContext(ctx, `DELETE FROM admin_token_vaults WHERE user_id=?`, user.ID); err != nil {
		t.Fatal(err)
	}
	initialized, err := service.VaultInitialized(ctx, user.ID)
	if err != nil || initialized {
		t.Fatalf("VaultInitialized() = %v, %v; want false", initialized, err)
	}

	legacyToken, _, err := service.CreateAPIToken(ctx, first.Session, "legacy", []string{"messages:send"}, nil, auth.Client{})
	if err != nil {
		t.Fatal(err)
	}
	if legacyToken.Revealable {
		t.Fatal("token created without vault should not be revealable")
	}

	// Login automatically initializes the vault.
	_, second, err := service.Login(ctx, "admin", password, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	initialized, err = service.VaultInitialized(ctx, user.ID)
	if err != nil || !initialized {
		t.Fatalf("VaultInitialized() after login = %v, %v; want true", initialized, err)
	}

	// Legacy token still unavailable until rotated.
	unlock, err := service.UnlockTokenVault(ctx, second.Session, password, auth.Client{IPAddress: "127.0.0.1"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.RevealAPIToken(ctx, second.Session, unlock.GrantToken, legacyToken.ID, auth.Client{}); !errors.Is(err, auth.ErrTokenSecretUnavailable) {
		t.Fatalf("reveal legacy token err = %v, want ErrTokenSecretUnavailable", err)
	}

	// Rotating legacy token seals it and makes it revealable.
	rotated, revealable, err := service.RotateAPIToken(ctx, second.Session, legacyToken.ID, auth.Client{})
	if err != nil || !revealable {
		t.Fatalf("RotateAPIToken(legacy) revealable=%v err=%v", revealable, err)
	}
	revealed, err := service.RevealAPIToken(ctx, second.Session, unlock.GrantToken, legacyToken.ID, auth.Client{})
	if err != nil || revealed.Token != rotated {
		t.Fatalf("RevealAPIToken(rotated legacy) = %q, %v; want %q", revealed.Token, err, rotated)
	}
}
