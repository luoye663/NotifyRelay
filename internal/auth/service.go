package auth

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"math"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
)

const (
	SessionCookieName       = "notifyrelay_session"
	CSRFCookieName          = "notifyrelay_csrf"
	SessionAbsolute         = 12 * time.Hour
	SessionIdle             = 2 * time.Hour
	RevokedTokenDeleteDelay = 24 * time.Hour
	activityInterval        = time.Minute
	lockDuration            = 5 * time.Minute
	maxLoginFailures        = 5
	maxFailureEntries       = 10000
	apiTokenFailureWindow   = time.Minute
	maxAPITokenFailures     = 60
)

// InputError 仅包含可公开的校验提示，供控制台按稳定标识展示。
type InputError struct {
	Reason  string
	Message string
}

func (e InputError) Error() string { return e.Message }

var (
	ErrSetupComplete       = errors.New("setup is already complete")
	ErrInvalidCredentials  = errors.New("invalid username or password")
	ErrLoginLocked         = errors.New("login temporarily locked")
	ErrUnauthorized        = errors.New("authentication required")
	ErrCSRF                = errors.New("invalid CSRF token")
	ErrNotFound            = errors.New("resource not found")
	ErrTokenInvalid        = errors.New("invalid API token")
	ErrScope               = errors.New("API token scope denied")
	ErrAllowedChannels     = errors.New("invalid direct channel allowlist")
	ErrTokenNotRevoked     = errors.New("API token must be revoked before deletion")
	ErrTokenDeleteCooldown = errors.New("revoked API token can only be deleted after 24 hours")
)

type User struct {
	ID, Username, PasswordHash string
	Enabled                    bool
	FailedLoginCount           int
	LockedUntil                *time.Time
	CreatedAt                  time.Time
}

type Session struct {
	ID, UserID, Username, IPAddress, UserAgent string
	TokenHash, CSRFHash                        []byte
	CreatedAt, LastSeenAt, ExpiresAt           time.Time
}

type SessionView struct {
	ID         string    `json:"id"`
	IPAddress  string    `json:"ip_address"`
	UserAgent  string    `json:"user_agent"`
	CreatedAt  time.Time `json:"created_at"`
	LastSeenAt time.Time `json:"last_seen_at"`
	ExpiresAt  time.Time `json:"expires_at"`
	Current    bool      `json:"current"`
}

type APIToken struct {
	ID, Name, Prefix                 string
	Hash                             []byte
	Scopes                           []string
	AllowedChannelIDs                []string
	DefaultRouteKey                  string
	RejectIfNoRoute                  bool
	RatePerSecond                    float64
	Burst                            int
	Enabled                          bool
	Revealable                       bool
	ExpiresAt, LastUsedAt, RevokedAt *time.Time
	CreatedAt, UpdatedAt             time.Time
}

type APITokenOptions struct {
	Name                      string
	Scopes, AllowedChannelIDs []string
	DefaultRouteKey           string
	RejectIfNoRoute           bool
	RatePerSecond             float64
	Burst                     int
	ExpiresAt                 *time.Time
	Enabled                   bool
}

type Audit struct {
	ID, ActorType, ActorID, Action, ResourceType, ResourceID, RequestID, IPAddress string
	Summary                                                                        map[string]any
	CreatedAt                                                                      time.Time
}

type Store interface {
	AdminCount(context.Context) (int, error)
	Setup(context.Context, User, Session, *TokenVault, Audit) error
	UserByUsername(context.Context, string) (User, error)
	RecordLoginFailure(context.Context, string, time.Time, time.Time) (int, error)
	RecordAudit(context.Context, Audit) error
	LoginSuccess(context.Context, string, Session, *TokenVault, Audit, time.Time) error
	SessionByTokenHash(context.Context, []byte) (Session, error)
	TouchSession(context.Context, string, time.Time) error
	DeleteSession(context.Context, string, string, Audit) (bool, error)
	ListSessions(context.Context, string, time.Time) ([]Session, error)
	ChangePassword(context.Context, string, string, string, []byte, *TokenVault, Audit, time.Time) error
	TokenVaultByUserID(context.Context, string) (TokenVault, error)
	UpsertTokenVault(context.Context, TokenVault) error
	ListAPITokens(context.Context) ([]APIToken, error)
	LoadEnabledAPITokens(context.Context) ([]APIToken, error)
	CreateAPIToken(context.Context, APIToken, *APITokenSecret, Audit) (APIToken, error)
	UpdateAPIToken(context.Context, APIToken, Audit) (APIToken, error)
	RotateAPIToken(context.Context, APIToken, *APITokenSecret, Audit) (APIToken, error)
	RevokeAPIToken(context.Context, string, Audit, time.Time) (bool, error)
	DeleteAPIToken(context.Context, string, Audit, time.Time) error
	APITokenSecretByID(context.Context, string) (APIToken, *APITokenSecret, error)
	TouchAPIToken(context.Context, string, time.Time) error
}

type Service struct {
	store           Store
	clock           clock.Clock
	ids             ids.Generator
	tokens          tokenRegistry
	mu              sync.Mutex
	failures        map[string]failureState
	apiAuthFailures map[string]failureState
	sessionActivity map[string]time.Time
	sessionWrites   map[string]time.Time
	tokenActivity   map[string]time.Time
	tokenWrites     map[string]time.Time
	reauth          map[[32]byte]reauthGrant
	vaultGrants     map[[32]byte]vaultUnlockGrant
	tokenRevealTTL  func(context.Context) time.Duration
	failureCapacity int
}

type reauthGrant struct {
	SessionID string
	ExpiresAt time.Time
}

type vaultUnlockGrant struct {
	SessionID  string
	UserID     string
	PrivateKey []byte
	ExpiresAt  time.Time
}

type failureState struct {
	Count       int
	LockedUntil time.Time
	LastAttempt time.Time
}

type Client struct{ IPAddress, UserAgent, RequestID string }

type Credentials struct {
	SessionToken, CSRFToken string
	Session                 Session
}

func NewService(ctx context.Context, store Store, timeSource clock.Clock, generator ids.Generator, capacity ...int) (*Service, error) {
	items, err := store.LoadEnabledAPITokens(ctx)
	if err != nil {
		return nil, fmt.Errorf("load API token registry: %w", err)
	}
	failureCapacity := maxFailureEntries
	if len(capacity) > 0 && capacity[0] > 0 {
		failureCapacity = capacity[0]
	}
	s := &Service{
		store:           store,
		clock:           timeSource,
		ids:             generator,
		failures:        map[string]failureState{},
		apiAuthFailures: map[string]failureState{},
		sessionActivity: map[string]time.Time{},
		sessionWrites:   map[string]time.Time{},
		tokenActivity:   map[string]time.Time{},
		tokenWrites:     map[string]time.Time{},
		reauth:          map[[32]byte]reauthGrant{},
		vaultGrants:     map[[32]byte]vaultUnlockGrant{},
		failureCapacity: failureCapacity,
	}
	s.tokens.init(items)
	return s, nil
}

func (s *Service) SetTokenRevealTTL(provider func(context.Context) time.Duration) {
	s.mu.Lock()
	s.tokenRevealTTL = provider
	s.mu.Unlock()
}

func (s *Service) TokenRevealTTL(ctx context.Context) time.Duration {
	s.mu.Lock()
	provider := s.tokenRevealTTL
	s.mu.Unlock()
	if provider == nil {
		return DefaultTokenRevealTTL
	}
	ttl := provider(ctx)
	minTTL := time.Duration(MinTokenRevealTTLSecond) * time.Second
	maxTTL := time.Duration(MaxTokenRevealTTLSecond) * time.Second
	if ttl < minTTL || ttl > maxTTL {
		return DefaultTokenRevealTTL
	}
	return ttl
}

func (s *Service) VaultInitialized(ctx context.Context, userID string) (bool, error) {
	_, err := s.store.TokenVaultByUserID(ctx, userID)
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

func (s *Service) UnlockTokenVault(ctx context.Context, session Session, password string, client Client) (VaultUnlock, error) {
	now := s.clock.Now()
	usernameKey := failureIdentity("reauth:user", session.Username)
	ipKey := "reauth:ip:" + client.IPAddress
	if s.failuresLimited(now, usernameKey, ipKey) {
		return VaultUnlock{}, ErrLoginLocked
	}
	user, err := s.store.UserByUsername(ctx, session.Username)
	if err != nil {
		return VaultUnlock{}, ErrUnauthorized
	}
	valid, err := VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		usernameLocked := s.recordFailure(usernameKey, now)
		ipLocked := s.recordFailure(ipKey, now)
		s.recordSecurityAudit(ctx, "api_token.vault.unlock.failed", "admin_session", session.ID, client, map[string]any{"reason": "invalid_credentials"}, now)
		if usernameLocked || ipLocked {
			return VaultUnlock{}, ErrLoginLocked
		}
		return VaultUnlock{}, ErrInvalidCredentials
	}
	s.clearFailures(usernameKey, ipKey)

	vault, err := s.store.TokenVaultByUserID(ctx, user.ID)
	if errors.Is(err, ErrNotFound) {
		vault, err = GenerateTokenVault(user.ID, password, now)
		if err != nil {
			return VaultUnlock{}, err
		}
		if err := s.store.UpsertTokenVault(ctx, vault); err != nil {
			return VaultUnlock{}, err
		}
	} else if err != nil {
		return VaultUnlock{}, err
	}
	_, privBytes, err := UnwrapTokenVault(vault, password)
	if err != nil {
		return VaultUnlock{}, err
	}

	grantToken, _, err := randomValue(32)
	if err != nil {
		clear(privBytes)
		return VaultUnlock{}, err
	}
	grantHash := sha256.Sum256([]byte(grantToken))
	ttl := s.TokenRevealTTL(ctx)
	expiresAt := now.Add(ttl)

	s.mu.Lock()
	s.sweepExpiredVaultGrantsLocked(now)
	s.clearSessionVaultGrantsLocked(session.ID)
	s.vaultGrants[grantHash] = vaultUnlockGrant{
		SessionID:  session.ID,
		UserID:     user.ID,
		PrivateKey: privBytes,
		ExpiresAt:  expiresAt,
	}
	s.mu.Unlock()

	if err := s.RecordAdminAudit(ctx, session, "api_token.vault.unlock", "admin_session", session.ID, client, map[string]any{"ttl_seconds": int(ttl.Seconds())}); err != nil {
		s.mu.Lock()
		if existing, ok := s.vaultGrants[grantHash]; ok {
			clear(existing.PrivateKey)
			delete(s.vaultGrants, grantHash)
		}
		s.mu.Unlock()
		return VaultUnlock{}, err
	}
	return VaultUnlock{GrantToken: grantToken, ExpiresAt: expiresAt, TTLSeconds: int(ttl.Seconds())}, nil
}

func (s *Service) LockTokenVault(ctx context.Context, session Session, grantToken string, client Client) error {
	now := s.clock.Now()
	locked := false
	s.mu.Lock()
	s.sweepExpiredVaultGrantsLocked(now)
	if grantToken != "" {
		hash := sha256.Sum256([]byte(grantToken))
		if existing, ok := s.vaultGrants[hash]; ok && existing.SessionID == session.ID {
			clear(existing.PrivateKey)
			delete(s.vaultGrants, hash)
			locked = true
		}
	} else {
		locked = s.clearSessionVaultGrantsLocked(session.ID)
	}
	s.mu.Unlock()
	if locked {
		return s.RecordAdminAudit(ctx, session, "api_token.vault.lock", "admin_session", session.ID, client, nil)
	}
	return nil
}

func (s *Service) RevealAPIToken(ctx context.Context, session Session, grantToken, tokenID string, client Client) (RevealedAPIToken, error) {
	if grantToken == "" {
		return RevealedAPIToken{}, ErrVaultLocked
	}
	now := s.clock.Now()
	hash := sha256.Sum256([]byte(grantToken))

	s.mu.Lock()
	s.sweepExpiredVaultGrantsLocked(now)
	grant, ok := s.vaultGrants[hash]
	if !ok || grant.SessionID != session.ID || grant.UserID != session.UserID || !grant.ExpiresAt.After(now) {
		s.mu.Unlock()
		return RevealedAPIToken{}, ErrVaultLocked
	}
	privBytes := bytes.Clone(grant.PrivateKey)
	expiresAt := grant.ExpiresAt
	s.mu.Unlock()
	defer clear(privBytes)

	privateKey, err := ecdh.X25519().NewPrivateKey(privBytes)
	if err != nil {
		return RevealedAPIToken{}, err
	}
	item, secret, err := s.store.APITokenSecretByID(ctx, tokenID)
	if err != nil {
		return RevealedAPIToken{}, err
	}
	if item.RevokedAt != nil || secret == nil {
		return RevealedAPIToken{}, ErrTokenSecretUnavailable
	}
	plaintext, err := OpenAPIToken(privateKey, *secret, item.Prefix, item.Hash)
	if err != nil {
		return RevealedAPIToken{}, err
	}
	if err := s.RecordAdminAudit(ctx, session, "api_token.reveal", "api_token", item.ID, client, map[string]any{"prefix": item.Prefix}); err != nil {
		return RevealedAPIToken{}, err
	}
	return RevealedAPIToken{ID: item.ID, Prefix: item.Prefix, Token: plaintext, ExpiresAt: expiresAt}, nil
}

func (s *Service) sweepExpiredVaultGrantsLocked(now time.Time) {
	for key, grant := range s.vaultGrants {
		if !grant.ExpiresAt.After(now) {
			clear(grant.PrivateKey)
			delete(s.vaultGrants, key)
		}
	}
}

func (s *Service) clearSessionVaultGrantsLocked(sessionID string) bool {
	cleared := false
	for key, grant := range s.vaultGrants {
		if grant.SessionID == sessionID {
			clear(grant.PrivateKey)
			delete(s.vaultGrants, key)
			cleared = true
		}
	}
	return cleared
}

func (s *Service) clearUserVaultGrantsLocked(userID string) {
	for key, grant := range s.vaultGrants {
		if grant.UserID == userID {
			clear(grant.PrivateKey)
			delete(s.vaultGrants, key)
		}
	}
}

func (s *Service) Reauthenticate(ctx context.Context, session Session, password string, client Client) (string, error) {
	now := s.clock.Now()
	usernameKey := failureIdentity("reauth:user", session.Username)
	ipKey := "reauth:ip:" + client.IPAddress
	if s.failuresLimited(now, usernameKey, ipKey) {
		return "", ErrLoginLocked
	}
	user, err := s.store.UserByUsername(ctx, session.Username)
	if err != nil {
		return "", ErrUnauthorized
	}
	valid, err := VerifyPassword(user.PasswordHash, password)
	if err != nil || !valid {
		usernameLocked := s.recordFailure(usernameKey, now)
		ipLocked := s.recordFailure(ipKey, now)
		s.recordSecurityAudit(ctx, "auth.reauth.failed", "admin_session", session.ID, client, map[string]any{"reason": "invalid_credentials"}, now)
		if usernameLocked || ipLocked {
			return "", ErrLoginLocked
		}
		return "", ErrInvalidCredentials
	}
	s.clearFailures(usernameKey, ipKey)
	value, _, err := randomValue(32)
	if err != nil {
		return "", err
	}
	hash := sha256.Sum256([]byte(value))
	s.mu.Lock()
	for existing, grant := range s.reauth {
		if !grant.ExpiresAt.After(now) {
			delete(s.reauth, existing)
		}
	}
	s.reauth[hash] = reauthGrant{SessionID: session.ID, ExpiresAt: now.Add(5 * time.Minute)}
	s.mu.Unlock()
	if err := s.RecordAdminAudit(ctx, session, "auth.reauth", "admin_session", session.ID, client, nil); err != nil {
		s.mu.Lock()
		delete(s.reauth, hash)
		s.mu.Unlock()
		return "", err
	}
	return value, nil
}

func (s *Service) ConsumeReauth(session Session, value string) bool {
	if value == "" {
		return false
	}
	hash := sha256.Sum256([]byte(value))
	s.mu.Lock()
	defer s.mu.Unlock()
	grant, ok := s.reauth[hash]
	delete(s.reauth, hash)
	return ok && grant.SessionID == session.ID && grant.ExpiresAt.After(s.clock.Now())
}

func (s *Service) RecordAdminAudit(ctx context.Context, session Session, action, resourceType, resourceID string, client Client, summary map[string]any) error {
	audit, err := s.audit("admin", session.UserID, action, resourceType, resourceID, client, summary, s.clock.Now())
	if err != nil {
		return err
	}
	return s.store.RecordAudit(ctx, audit)
}

func (s *Service) RecordSecurityAudit(ctx context.Context, action, resourceType, resourceID string, client Client, summary map[string]any) error {
	audit, err := s.audit("system", "", action, resourceType, resourceID, client, summary, s.clock.Now())
	if err != nil {
		return err
	}
	return s.store.RecordAudit(ctx, audit)
}

func (s *Service) SetupStatus(ctx context.Context) (bool, error) {
	count, err := s.store.AdminCount(ctx)
	return count == 0, err
}

func (s *Service) SetupRateLimited(username string, client Client) bool {
	now := s.clock.Now()
	return s.failuresLimited(now, failureIdentity("setup:user", username), "setup:ip:"+client.IPAddress)
}

func (s *Service) LoginRateLimited(username string, client Client) bool {
	now := s.clock.Now()
	return s.failuresLimited(now, failureIdentity("user", strings.TrimSpace(username)), "ip:"+client.IPAddress)
}

func (s *Service) RecordSetupFailure(ctx context.Context, username, reason string, client Client) {
	now := s.clock.Now()
	s.recordFailure(failureIdentity("setup:user", username), now)
	s.recordFailure("setup:ip:"+client.IPAddress, now)
	s.recordSecurityAudit(ctx, "auth.setup.failed", "admin_user", "", client, map[string]any{"reason": reason}, now)
}

func (s *Service) Setup(ctx context.Context, username, password string, client Client) (User, Credentials, error) {
	username = strings.TrimSpace(username)
	if username == "" || len(username) > 128 {
		return User{}, Credentials{}, InputError{Reason: "USERNAME_LENGTH", Message: "username must be between 1 and 128 characters"}
	}
	now := s.clock.Now()
	usernameKey := failureIdentity("setup:user", username)
	ipKey := "setup:ip:" + client.IPAddress
	if s.failuresLimited(now, usernameKey, ipKey) {
		return User{}, Credentials{}, ErrLoginLocked
	}
	hash, err := HashPassword(password)
	if err != nil {
		usernameLocked := s.recordFailure(usernameKey, now)
		ipLocked := s.recordFailure(ipKey, now)
		if usernameLocked || ipLocked {
			return User{}, Credentials{}, ErrLoginLocked
		}
		return User{}, Credentials{}, err
	}
	userID, err := s.ids.New()
	if err != nil {
		return User{}, Credentials{}, err
	}
	user := User{ID: userID, Username: username, PasswordHash: hash, Enabled: true, CreatedAt: now}
	vault, err := GenerateTokenVault(user.ID, password, now)
	if err != nil {
		return User{}, Credentials{}, err
	}
	credentials, err := s.newCredentials(user, client, now)
	if err != nil {
		return User{}, Credentials{}, err
	}
	audit, err := s.audit("admin", user.ID, "auth.setup", "admin_user", user.ID, client, map[string]any{"username": username}, now)
	if err != nil {
		return User{}, Credentials{}, err
	}
	if err := s.store.Setup(ctx, user, credentials.Session, &vault, audit); err != nil {
		return User{}, Credentials{}, err
	}
	s.clearFailures(usernameKey, ipKey)
	return user, credentials, nil
}

func (s *Service) Login(ctx context.Context, username, password string, client Client) (User, Credentials, error) {
	now := s.clock.Now()
	username = strings.TrimSpace(username)
	usernameKey := failureIdentity("user", username)
	ipKey := "ip:" + client.IPAddress
	if s.failuresLimited(now, usernameKey, ipKey) {
		return User{}, Credentials{}, ErrLoginLocked
	}
	user, err := s.store.UserByUsername(ctx, username)
	if err != nil && !errors.Is(err, ErrNotFound) {
		return User{}, Credentials{}, err
	}
	valid := err == nil && user.Enabled
	if valid && user.LockedUntil != nil && now.Before(*user.LockedUntil) {
		return User{}, Credentials{}, ErrInvalidCredentials
	}
	if valid {
		valid, err = VerifyPassword(user.PasswordHash, password)
		if err != nil {
			valid = false
		}
	} else {
		// Equalize most of the unknown-user path without exposing whether the account exists.
		_, _ = HashPassword("notifyrelay-invalid-login")
	}
	if !valid {
		usernameLocked := s.recordFailure(usernameKey, now)
		ipLocked := s.recordFailure(ipKey, now)
		locked := usernameLocked || ipLocked
		if user.ID != "" {
			count, storeErr := s.store.RecordLoginFailure(ctx, user.ID, now, now.Add(lockDuration))
			if storeErr != nil {
				return User{}, Credentials{}, storeErr
			}
			locked = locked || count >= maxLoginFailures
		}
		s.recordLoginFailureAudit(ctx, user.ID, client, now)
		if locked {
			return User{}, Credentials{}, ErrLoginLocked
		}
		return User{}, Credentials{}, ErrInvalidCredentials
	}
	credentials, err := s.newCredentials(user, client, now)
	if err != nil {
		return User{}, Credentials{}, err
	}
	var newVault *TokenVault
	if _, vaultErr := s.store.TokenVaultByUserID(ctx, user.ID); errors.Is(vaultErr, ErrNotFound) {
		generated, genErr := GenerateTokenVault(user.ID, password, now)
		if genErr != nil {
			return User{}, Credentials{}, genErr
		}
		newVault = &generated
	} else if vaultErr != nil {
		return User{}, Credentials{}, vaultErr
	}
	audit, err := s.audit("admin", user.ID, "auth.login", "admin_session", credentials.Session.ID, client, nil, now)
	if err != nil {
		return User{}, Credentials{}, err
	}
	if err := s.store.LoginSuccess(ctx, user.ID, credentials.Session, newVault, audit, now); err != nil {
		return User{}, Credentials{}, err
	}
	s.clearFailures(usernameKey, ipKey)
	return user, credentials, nil
}

func (s *Service) AuthenticateSession(ctx context.Context, token string) (Session, error) {
	if token == "" {
		return Session{}, ErrUnauthorized
	}
	hash := sha256.Sum256([]byte(token))
	session, err := s.store.SessionByTokenHash(ctx, hash[:])
	if err != nil || !session.ExpiresAt.After(s.clock.Now()) {
		return Session{}, ErrUnauthorized
	}
	now := s.clock.Now()
	s.mu.Lock()
	last, exists := s.sessionActivity[session.ID]
	if !exists {
		last = session.LastSeenAt
	}
	if now.Sub(last) > SessionIdle {
		s.mu.Unlock()
		return Session{}, ErrUnauthorized
	}
	s.sessionActivity[session.ID] = now
	lastWrite := s.sessionWrites[session.ID]
	if lastWrite.IsZero() {
		lastWrite = session.LastSeenAt
	}
	shouldWrite := now.Sub(lastWrite) >= activityInterval
	if shouldWrite {
		s.sessionWrites[session.ID] = now
	}
	s.mu.Unlock()
	if shouldWrite {
		_ = s.store.TouchSession(ctx, session.ID, now)
	}
	return session, nil
}

func VerifyCSRF(session Session, value string) bool {
	hash := sha256.Sum256([]byte(value))
	return len(session.CSRFHash) == len(hash) && subtle.ConstantTimeCompare(session.CSRFHash, hash[:]) == 1
}

func (s *Service) Logout(ctx context.Context, session Session, client Client) error {
	audit, err := s.audit("admin", session.UserID, "auth.logout", "admin_session", session.ID, client, nil, s.clock.Now())
	if err != nil {
		return err
	}
	_, err = s.store.DeleteSession(ctx, session.UserID, session.ID, audit)
	s.mu.Lock()
	delete(s.sessionActivity, session.ID)
	delete(s.sessionWrites, session.ID)
	for hash, grant := range s.reauth {
		if grant.SessionID == session.ID {
			delete(s.reauth, hash)
		}
	}
	s.clearSessionVaultGrantsLocked(session.ID)
	s.mu.Unlock()
	return err
}

func (s *Service) Sessions(ctx context.Context, current Session) ([]SessionView, error) {
	items, err := s.store.ListSessions(ctx, current.UserID, s.clock.Now())
	if err != nil {
		return nil, err
	}
	result := make([]SessionView, 0, len(items))
	for _, item := range items {
		result = append(result, SessionView{ID: item.ID, IPAddress: item.IPAddress, UserAgent: item.UserAgent, CreatedAt: item.CreatedAt, LastSeenAt: item.LastSeenAt, ExpiresAt: item.ExpiresAt, Current: item.ID == current.ID})
	}
	return result, nil
}

func (s *Service) RevokeSession(ctx context.Context, current Session, id string, client Client) (bool, error) {
	audit, err := s.audit("admin", current.UserID, "auth.session.revoke", "admin_session", id, client, nil, s.clock.Now())
	if err != nil {
		return false, err
	}
	deleted, err := s.store.DeleteSession(ctx, current.UserID, id, audit)
	if deleted {
		s.mu.Lock()
		delete(s.sessionActivity, id)
		delete(s.sessionWrites, id)
		s.clearSessionVaultGrantsLocked(id)
		s.mu.Unlock()
	}
	return deleted, err
}

func (s *Service) ChangePassword(ctx context.Context, current Session, oldPassword, newPassword string, client Client) (string, error) {
	user, err := s.store.UserByUsername(ctx, current.Username)
	if err != nil {
		return "", ErrUnauthorized
	}
	matched, err := VerifyPassword(user.PasswordHash, oldPassword)
	if err != nil || !matched {
		return "", ErrInvalidCredentials
	}
	hash, err := HashPassword(newPassword)
	if err != nil {
		return "", err
	}
	now := s.clock.Now()
	var updatedVault TokenVault
	existingVault, vaultErr := s.store.TokenVaultByUserID(ctx, current.UserID)
	switch {
	case errors.Is(vaultErr, ErrNotFound):
		updatedVault, err = GenerateTokenVault(current.UserID, newPassword, now)
	case vaultErr != nil:
		return "", vaultErr
	default:
		updatedVault, err = RewrapTokenVault(existingVault, oldPassword, newPassword, now)
	}
	if err != nil {
		return "", err
	}
	csrf, csrfHash, err := randomValue(32)
	if err != nil {
		return "", err
	}
	audit, err := s.audit("admin", current.UserID, "auth.password.change", "admin_user", current.UserID, client, nil, now)
	if err != nil {
		return "", err
	}
	if err := s.store.ChangePassword(ctx, current.UserID, current.ID, hash, csrfHash, &updatedVault, audit, now); err != nil {
		return "", err
	}
	s.mu.Lock()
	s.sessionActivity = map[string]time.Time{current.ID: now}
	s.sessionWrites = map[string]time.Time{current.ID: now}
	s.clearUserVaultGrantsLocked(current.UserID)
	s.mu.Unlock()
	return csrf, nil
}

func (s *Service) ListAPITokens(ctx context.Context) ([]APIToken, error) {
	return s.store.ListAPITokens(ctx)
}

func (s *Service) CreateAPIToken(ctx context.Context, actor Session, name string, scopes []string, expiresAt *time.Time, client Client) (APIToken, string, error) {
	return s.CreateAPITokenWithOptions(ctx, actor, APITokenOptions{Name: name, Scopes: scopes, ExpiresAt: expiresAt, Enabled: true, RatePerSecond: 100, Burst: 200}, client)
}

func (s *Service) CreateAPITokenWithOptions(ctx context.Context, actor Session, options APITokenOptions, client Client) (APIToken, string, error) {
	if err := validateTokenOptions(options, s.clock.Now()); err != nil {
		return APIToken{}, "", err
	}
	token, hash, prefix, err := newAPITokenValue()
	if err != nil {
		return APIToken{}, "", err
	}
	id, err := s.ids.New()
	if err != nil {
		return APIToken{}, "", err
	}
	now := s.clock.Now()
	var secret *APITokenSecret
	if vault, vaultErr := s.store.TokenVaultByUserID(ctx, actor.UserID); vaultErr == nil {
		sealed, sealErr := SealAPIToken(vault.PublicKey, id, prefix, token, now)
		if sealErr != nil {
			return APIToken{}, "", sealErr
		}
		secret = &sealed
	} else if !errors.Is(vaultErr, ErrNotFound) {
		return APIToken{}, "", vaultErr
	}
	item := APIToken{ID: id, Name: strings.TrimSpace(options.Name), Prefix: prefix, Hash: hash, Scopes: options.Scopes, AllowedChannelIDs: options.AllowedChannelIDs, DefaultRouteKey: strings.TrimSpace(options.DefaultRouteKey), RejectIfNoRoute: options.RejectIfNoRoute, RatePerSecond: options.RatePerSecond, Burst: options.Burst, Enabled: options.Enabled, Revealable: secret != nil, ExpiresAt: options.ExpiresAt, CreatedAt: now, UpdatedAt: now}
	audit, err := s.audit("admin", actor.UserID, "api_token.create", "api_token", id, client, map[string]any{"name": item.Name, "scopes": item.Scopes, "allowed_channel_ids": item.AllowedChannelIDs}, now)
	if err != nil {
		return APIToken{}, "", err
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	saved, err := s.store.CreateAPIToken(ctx, item, secret, audit)
	if err != nil {
		return APIToken{}, "", err
	}
	s.tokens.replace(saved)
	return item, token, nil
}

func (s *Service) UpdateAPIToken(ctx context.Context, actor Session, item APIToken, client Client) error {
	if err := validateTokenOptions(APITokenOptions{Name: item.Name, Scopes: item.Scopes, AllowedChannelIDs: item.AllowedChannelIDs, DefaultRouteKey: item.DefaultRouteKey, RejectIfNoRoute: item.RejectIfNoRoute, RatePerSecond: item.RatePerSecond, Burst: item.Burst, ExpiresAt: item.ExpiresAt, Enabled: item.Enabled}, s.clock.Now()); err != nil {
		return err
	}
	item.UpdatedAt = s.clock.Now()
	audit, err := s.audit("admin", actor.UserID, "api_token.update", "api_token", item.ID, client, map[string]any{"name": item.Name, "scopes": item.Scopes, "enabled": item.Enabled}, item.UpdatedAt)
	if err != nil {
		return err
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	saved, err := s.store.UpdateAPIToken(ctx, item, audit)
	if err != nil {
		return err
	}
	s.tokens.replace(saved)
	return nil
}

func validateTokenOptions(options APITokenOptions, now time.Time) error {
	if options.RatePerSecond <= 0 || options.RatePerSecond > 10000 || options.Burst < 1 || options.Burst > 100000 {
		return InputError{Reason: "TOKEN_RATE", Message: "rate_per_second and burst must be within limits"}
	}

	seen := map[string]bool{}
	scopes := map[string]bool{}
	for _, scope := range options.Scopes {
		scopes[scope] = true
	}
	if scopes["messages:send:direct"] && !scopes["messages:send"] {
		return InputError{Reason: "TOKEN_DIRECT_SCOPE", Message: "messages:send:direct scope requires messages:send"}
	}
	if scopes["messages:send:routes-and-direct"] && (!scopes["messages:send"] || !scopes["messages:send:direct"]) {
		return InputError{Reason: "TOKEN_BOTH_SCOPE", Message: "messages:send:routes-and-direct scope requires send and direct scopes"}
	}
	if len(options.AllowedChannelIDs) > 0 && !scopes["messages:send:direct"] {
		return InputError{Reason: "TOKEN_ALLOWLIST_SCOPE", Message: "allowed_channel_ids requires messages:send:direct scope"}
	}
	if scopes["messages:send:direct"] && (len(options.AllowedChannelIDs) == 0 || len(options.AllowedChannelIDs) > 500) {
		return ErrAllowedChannels
	}
	for _, id := range options.AllowedChannelIDs {
		if strings.TrimSpace(id) == "" || len(id) > 128 || seen[id] {
			return ErrAllowedChannels
		}
		seen[id] = true
	}
	if !utf8.ValidString(options.DefaultRouteKey) || utf8.RuneCountInString(options.DefaultRouteKey) > 256 {
		return InputError{Reason: "TOKEN_ROUTE_KEY", Message: "default_route_key must be at most 256 characters"}
	}
	return validateTokenInput(options.Name, options.Scopes, options.ExpiresAt, now)
}

func (s *Service) RotateAPIToken(ctx context.Context, actor Session, id string, client Client) (string, bool, error) {
	token, hash, prefix, err := newAPITokenValue()
	if err != nil {
		return "", false, err
	}
	now := s.clock.Now()
	var secret *APITokenSecret
	if vault, vaultErr := s.store.TokenVaultByUserID(ctx, actor.UserID); vaultErr == nil {
		sealed, sealErr := SealAPIToken(vault.PublicKey, id, prefix, token, now)
		if sealErr != nil {
			return "", false, sealErr
		}
		secret = &sealed
	} else if !errors.Is(vaultErr, ErrNotFound) {
		return "", false, vaultErr
	}
	item := APIToken{ID: id, Prefix: prefix, Hash: hash, Revealable: secret != nil, UpdatedAt: now}
	audit, err := s.audit("admin", actor.UserID, "api_token.rotate", "api_token", id, client, nil, now)
	if err != nil {
		return "", false, err
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	saved, err := s.store.RotateAPIToken(ctx, item, secret, audit)
	if err != nil {
		return "", false, err
	}
	s.tokens.replace(saved)
	return token, secret != nil, nil
}

func (s *Service) RevokeAPIToken(ctx context.Context, actor Session, id string, client Client) (bool, error) {
	now := s.clock.Now()
	audit, err := s.audit("admin", actor.UserID, "api_token.revoke", "api_token", id, client, nil, now)
	if err != nil {
		return false, err
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	changed, err := s.store.RevokeAPIToken(ctx, id, audit, now)
	if err == nil {
		s.tokens.replace(APIToken{ID: id})
	}
	return changed, err
}

func (s *Service) DeleteAPIToken(ctx context.Context, actor Session, id string, client Client) error {
	now := s.clock.Now()
	audit, err := s.audit("admin", actor.UserID, "api_token.delete", "api_token", id, client, nil, now)
	if err != nil {
		return err
	}
	s.tokens.mu.Lock()
	defer s.tokens.mu.Unlock()
	if err := s.store.DeleteAPIToken(ctx, id, audit, now.Add(-RevokedTokenDeleteDelay)); err != nil {
		return err
	}
	s.tokens.replace(APIToken{ID: id})
	s.mu.Lock()
	delete(s.tokenActivity, id)
	delete(s.tokenWrites, id)
	s.mu.Unlock()
	return nil
}

func (s *Service) AuthenticateAPIToken(ctx context.Context, value string, requiredScopes ...string) (TokenMetadata, error) {
	if !strings.HasPrefix(value, "nr_live_") {
		return TokenMetadata{}, ErrTokenInvalid
	}
	// 常规令牌为 51 字节，在栈上完成字符串到字节切片的转换。
	var buf [sha256.BlockSize]byte
	hash := sha256.Sum256(append(buf[:0], value...))
	item := (*s.tokens.snapshot.Load())[hash]
	now := s.clock.Now()
	if item == nil || (item.expiresAt != nil && !item.expiresAt.After(now)) {
		return TokenMetadata{}, ErrTokenInvalid
	}
	for _, required := range requiredScopes {
		if !item.HasScope(required) {
			return TokenMetadata{}, ErrScope
		}
	}
	s.mu.Lock()
	last := s.tokenWrites[item.ID]
	shouldWrite := last.IsZero() || now.Sub(last) >= activityInterval
	s.tokenActivity[item.ID] = now
	if shouldWrite {
		s.tokenWrites[item.ID] = now
	}
	s.mu.Unlock()
	if shouldWrite {
		_ = s.store.TouchAPIToken(ctx, item.ID, now)
	}
	return *item, nil
}

func (s *Service) FlushActivity(ctx context.Context) {
	s.mu.Lock()
	sessions := make(map[string]time.Time, len(s.sessionActivity))
	for id, value := range s.sessionActivity {
		sessions[id] = value
	}
	tokens := make(map[string]time.Time, len(s.tokenActivity))
	for id, value := range s.tokenActivity {
		tokens[id] = value
	}
	s.mu.Unlock()
	for id, value := range sessions {
		_ = s.store.TouchSession(ctx, id, value)
	}
	for id, value := range tokens {
		_ = s.store.TouchAPIToken(ctx, id, value)
	}
}

func (s *Service) newCredentials(user User, client Client, now time.Time) (Credentials, error) {
	id, err := s.ids.New()
	if err != nil {
		return Credentials{}, err
	}
	token, tokenHash, err := randomValue(32)
	if err != nil {
		return Credentials{}, err
	}
	csrf, csrfHash, err := randomValue(32)
	if err != nil {
		return Credentials{}, err
	}
	session := Session{ID: id, UserID: user.ID, Username: user.Username, TokenHash: tokenHash, CSRFHash: csrfHash, IPAddress: client.IPAddress, UserAgent: truncate(client.UserAgent, 512), CreatedAt: now, LastSeenAt: now, ExpiresAt: now.Add(SessionAbsolute)}
	return Credentials{SessionToken: token, CSRFToken: csrf, Session: session}, nil
}

func (s *Service) audit(actorType, actorID, action, resourceType, resourceID string, client Client, summary map[string]any, now time.Time) (Audit, error) {
	id, err := s.ids.New()
	if err != nil {
		return Audit{}, err
	}
	if summary == nil {
		summary = map[string]any{}
	}
	return Audit{ID: id, ActorType: actorType, ActorID: actorID, Action: action, ResourceType: resourceType, ResourceID: resourceID, RequestID: client.RequestID, IPAddress: client.IPAddress, Summary: summary, CreatedAt: now}, nil
}

func (s *Service) recordLoginFailureAudit(ctx context.Context, userID string, client Client, now time.Time) {
	s.recordSecurityAudit(ctx, "auth.login.failed", "admin_user", userID, client, map[string]any{"reason": "invalid_credentials"}, now)
}

func (s *Service) recordSecurityAudit(ctx context.Context, action, resourceType, resourceID string, client Client, summary map[string]any, now time.Time) {
	audit, err := s.audit("system", "", action, resourceType, resourceID, client, summary, now)
	if err == nil {
		_ = s.store.RecordAudit(ctx, audit)
	}
}

func (s *Service) failuresLimited(now time.Time, keys ...string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) >= s.failureCapacity {
		s.cleanupFailuresLocked(now)
		if len(s.failures) >= s.failureCapacity {
			return true
		}
	}
	for _, key := range keys {
		if now.Before(s.failures[key].LockedUntil) {
			return true
		}
	}
	return false
}
func (s *Service) recordFailure(key string, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.failures) >= s.failureCapacity {
		s.cleanupFailuresLocked(now)
		if len(s.failures) >= s.failureCapacity {
			return true
		}
	}
	state := s.failures[key]
	if !state.LockedUntil.IsZero() && !now.Before(state.LockedUntil) {
		state = failureState{}
	}
	state.Count++
	state.LastAttempt = now
	if state.Count >= maxLoginFailures {
		state.LockedUntil = now.Add(lockDuration)
	}
	s.failures[key] = state
	return now.Before(state.LockedUntil)
}

func (s *Service) cleanupFailuresLocked(now time.Time) {
	for key, state := range s.failures {
		if now.Sub(state.LastAttempt) >= lockDuration {
			delete(s.failures, key)
		}
	}
}

func (s *Service) APITokenAuthRateLimited(ip string) (bool, int) {
	if ip == "" {
		return false, 0
	}
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.apiAuthFailures) >= s.failureCapacity {
		s.cleanupAPITokenFailuresLocked(now)
		if len(s.apiAuthFailures) >= s.failureCapacity {
			return true, int(apiTokenFailureWindow.Seconds())
		}
	}
	state, ok := s.apiAuthFailures[ip]
	if !ok || !now.Before(state.LockedUntil) {
		return false, 0
	}
	wait := int(math.Ceil(state.LockedUntil.Sub(now).Seconds()))
	if wait < 1 {
		wait = 1
	}
	return true, wait
}

func (s *Service) RecordAPITokenAuthFailure(ip string) {
	if ip == "" {
		return
	}
	now := s.clock.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(s.apiAuthFailures) >= s.failureCapacity {
		s.cleanupAPITokenFailuresLocked(now)
		if len(s.apiAuthFailures) >= s.failureCapacity {
			return
		}
	}
	state := s.apiAuthFailures[ip]
	if (!state.LockedUntil.IsZero() && !now.Before(state.LockedUntil)) || (!state.LastAttempt.IsZero() && now.Sub(state.LastAttempt) >= apiTokenFailureWindow) {
		state = failureState{}
	}
	state.Count++
	state.LastAttempt = now
	if state.Count >= maxAPITokenFailures {
		state.LockedUntil = now.Add(apiTokenFailureWindow)
	}
	s.apiAuthFailures[ip] = state
}

func (s *Service) cleanupAPITokenFailuresLocked(now time.Time) {
	for key, state := range s.apiAuthFailures {
		if now.Sub(state.LastAttempt) >= apiTokenFailureWindow && !now.Before(state.LockedUntil) {
			delete(s.apiAuthFailures, key)
		}
	}
}
func (s *Service) clearFailures(keys ...string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, key := range keys {
		delete(s.failures, key)
	}
}

func failureIdentity(scope, username string) string {
	identity := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(username))))
	return scope + ":" + base64.RawURLEncoding.EncodeToString(identity[:])
}

func randomValue(size int) (string, []byte, error) {
	raw := make([]byte, size)
	if _, err := rand.Read(raw); err != nil {
		return "", nil, err
	}
	value := base64.RawURLEncoding.EncodeToString(raw)
	hash := sha256.Sum256([]byte(value))
	return value, hash[:], nil
}
func newAPITokenValue() (string, []byte, string, error) {
	value, _, err := randomValue(32)
	if err != nil {
		return "", nil, "", err
	}
	token := "nr_live_" + value
	hash := sha256.Sum256([]byte(token))
	return token, hash[:], token[:min(20, len(token))], nil
}
func validateTokenInput(name string, scopes []string, expiresAt *time.Time, now time.Time) error {
	if strings.TrimSpace(name) == "" || len(name) > 128 {
		return InputError{Reason: "TOKEN_NAME_LENGTH", Message: "token name must be between 1 and 128 characters"}
	}
	if len(scopes) == 0 {
		return InputError{Reason: "TOKEN_SCOPE_REQUIRED", Message: "at least one scope is required"}
	}
	seen := map[string]bool{}
	for _, scope := range scopes {
		if _, ok := scopeBits[scope]; !ok {
			return InputError{Reason: "TOKEN_SCOPE_INVALID", Message: "invalid API token scope"}
		}
		if seen[scope] {
			return InputError{Reason: "TOKEN_SCOPE_DUPLICATE", Message: "duplicate API token scope"}
		}
		seen[scope] = true
	}
	if expiresAt != nil && !expiresAt.After(now) {
		return InputError{Reason: "TOKEN_EXPIRATION", Message: "token expiration must be in the future"}
	}
	return nil
}
func truncate(value string, limit int) string {
	if len(value) > limit {
		return value[:limit]
	}
	return value
}
