// Package queue implements durable delivery scheduling and worker lifecycle.
package queue

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/faultinject"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/management"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
	"github.com/luoye663/NotifyRelay/internal/secrets"
)

var (
	ErrNotFound   = errors.New("delivery not found")
	ErrConflict   = errors.New("delivery state conflict")
	ErrInvalid    = errors.New("invalid delivery operation")
	ErrStaleLease = errors.New("stale delivery lease")
)

type Channel struct {
	ID, ProviderType, ConfigJSON string
	Enabled                      bool
	RatePerSecond                float64
	Burst, MaxConcurrency        int
	TimeoutMS                    int
	CipherVersion                int
	Nonce, Ciphertext            []byte
	ConsecutiveFailures          int
}

type ClaimedDelivery struct {
	ID, MessageID, ChannelID, Kind, ProviderType, PayloadJSON, LeaseToken, RetryPolicyID string
	AttemptNo, MaxAttempts                                                               int
	LeaseUntil, StartedAt                                                                time.Time
	RetryPolicy                                                                          retrypolicy.Policy
}

type Completion struct {
	DeliveryID, ChannelID, Kind, LeaseToken, Outcome, ErrorCode, ErrorMessage string
	ProviderMessageID, ResponseExcerpt                                        string
	HTTPStatus                                                                int
	Retryable                                                                 bool
	RetryAfter, AvailableAt, FinishedAt, BlockedUntil                         time.Time
	HealthStatus                                                              string
	ConsecutiveFailures                                                       int
	PersistHealth                                                             bool
}

type Attempt struct {
	ID                string     `json:"id"`
	AttemptNo         int        `json:"attempt_no"`
	StartedAt         time.Time  `json:"started_at"`
	FinishedAt        *time.Time `json:"finished_at,omitempty"`
	DurationMS        *int64     `json:"duration_ms,omitempty"`
	Outcome           string     `json:"outcome"`
	Retryable         *bool      `json:"retryable,omitempty"`
	RetryAfterMS      *int64     `json:"retry_after_ms,omitempty"`
	HTTPStatus        *int       `json:"http_status,omitempty"`
	ProviderCode      string     `json:"provider_code,omitempty"`
	ProviderMessageID string     `json:"provider_message_id,omitempty"`
	ErrorMessage      string     `json:"error_message,omitempty"`
	ResponseExcerpt   string     `json:"response_excerpt,omitempty"`
}

type Delivery struct {
	ID                 string     `json:"id"`
	MessageID          string     `json:"message_id"`
	ChannelID          string     `json:"channel_id"`
	ChannelName        string     `json:"channel_name"`
	ProviderType       string     `json:"provider_type"`
	Kind               string     `json:"kind"`
	Status             string     `json:"status"`
	ReplayOfDeliveryID string     `json:"replay_of_delivery_id,omitempty"`
	Priority           int        `json:"priority"`
	AttemptCount       int        `json:"attempt_count"`
	MaxAttempts        int        `json:"max_attempts"`
	RetryPolicyID      string     `json:"retry_policy_id"`
	AvailableAt        time.Time  `json:"available_at"`
	LeaseUntil         *time.Time `json:"lease_until,omitempty"`
	FirstAttemptAt     *time.Time `json:"first_attempt_at,omitempty"`
	CompletedAt        *time.Time `json:"completed_at,omitempty"`
	ProviderMessageID  string     `json:"provider_message_id,omitempty"`
	LastErrorCode      string     `json:"last_error_code,omitempty"`
	LastErrorMessage   string     `json:"last_error_message,omitempty"`
	LastHTTPStatus     *int       `json:"last_http_status,omitempty"`
	CreatedAt          time.Time  `json:"created_at"`
	UpdatedAt          time.Time  `json:"updated_at"`
	Attempts           []Attempt  `json:"attempts,omitempty"`
}

type Actor struct{ ID, RequestID, IPAddress string }

type ListOptions struct {
	Dead                                 bool
	Cursor                               *management.Cursor
	Limit                                int
	Status, Channel, Provider, MessageID string
	FromMS, ToMS                         int64
}

type Page struct {
	Items      []Delivery `json:"items"`
	NextCursor string     `json:"next_cursor,omitempty"`
}

type Store interface {
	ListChannels(context.Context) ([]Channel, error)
	ClaimDue(context.Context, string, string, int, time.Time, time.Time) ([]ClaimedDelivery, error)
	NextWake(context.Context, string, time.Time) (time.Time, bool, error)
	DiscoverDue(context.Context, time.Time) ([]string, error)
	NextLeaseExpiry(context.Context) (time.Time, bool, error)
	Complete(context.Context, Completion) (bool, error)
	RecoverExpired(context.Context, time.Time, int, func(int, retrypolicy.Policy) time.Duration) (int, error)
	List(context.Context, ListOptions) (Page, error)
	Get(context.Context, string) (Delivery, error)
	Cancel(context.Context, string, Actor, time.Time) error
	RetryNow(context.Context, string, Actor, time.Time) error
	Replay(context.Context, string, Actor, time.Time, string) (string, error)
	Batch(context.Context, []string, bool, Actor, time.Time, func() (string, error)) ([]string, error)
}

type Jitter func(time.Duration) time.Duration

type Manager struct {
	store        Store
	providers    *providers.Registry
	secrets      *secrets.Manager
	clock        clock.Clock
	ids          ids.Generator
	logger       *slog.Logger
	jitter       Jitter
	customJitter bool
	owner        string
	ctx          context.Context
	cancel       context.CancelFunc
	workCtx      context.Context
	workCancel   context.CancelFunc
	mu           sync.Mutex
	runtimes     map[string]*runtime
	schedulers   sync.WaitGroup
	workers      sync.WaitGroup
	maintenance  sync.WaitGroup
	running      atomic.Bool
	leaseWake    chan struct{}
	onCompleted  func(Completion)
	metrics      *observability.Metrics
}

type runtime struct {
	channel                                             Channel
	cancel                                              context.CancelFunc
	manager                                             *Manager
	limiter                                             *tokenBucket
	mu                                                  sync.Mutex
	completionMu                                        sync.Mutex
	inflight, failures, retryableFailures, circuitLevel int
	lastSuccessPersist                                  time.Time
	wake                                                chan struct{}
}

type runtimeHealth struct {
	failures, retryableFailures, circuitLevel int
	lastSuccessPersist                        time.Time
}

func NewManager(store Store, registry *providers.Registry, manager *secrets.Manager, timeSource clock.Clock, generator ids.Generator, logger *slog.Logger, jitter Jitter) *Manager {
	customJitter := jitter != nil
	if jitter == nil {
		jitter = func(value time.Duration) time.Duration { return value }
	}
	owner, err := randomToken()
	if err != nil {
		owner = fmt.Sprintf("worker-%d", time.Now().UnixNano())
	}
	return &Manager{store: store, providers: registry, secrets: manager, clock: timeSource, ids: generator, logger: logger, jitter: jitter, customJitter: customJitter, owner: owner, runtimes: map[string]*runtime{}, leaseWake: make(chan struct{}, 1)}
}

func (m *Manager) SetOnCompleted(callback func(Completion))  { m.onCompleted = callback }
func (m *Manager) SetMetrics(metrics *observability.Metrics) { m.metrics = metrics }

func (m *Manager) Start(ctx context.Context) error {
	m.mu.Lock()
	if m.running.Load() {
		m.mu.Unlock()
		return nil
	}
	m.ctx, m.cancel = context.WithCancel(ctx)
	// Parent cancellation stops schedulers through m.ctx. Provider calls keep
	// their own context until Close drains them or reaches its deadline.
	m.workCtx, m.workCancel = context.WithCancel(context.Background())
	m.running.Store(true)
	m.mu.Unlock()
	if _, err := m.store.RecoverExpired(ctx, m.clock.Now(), 1000, m.backoff); err != nil {
		m.running.Store(false)
		m.cancel()
		m.workCancel()
		return err
	}
	if err := m.Reload(ctx); err != nil {
		m.running.Store(false)
		m.cancel()
		m.workCancel()
		return err
	}
	m.maintenance.Add(1)
	go func() { defer m.maintenance.Done(); m.maintenanceLoop() }()
	return nil
}

func (m *Manager) Ready() bool { return m.running.Load() }

func (m *Manager) Reload(ctx context.Context) error {
	channels, err := m.store.ListChannels(ctx)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running.Load() {
		return nil
	}
	for _, old := range m.runtimes {
		old.cancel()
	}
	m.schedulers.Wait()
	m.runtimes = make(map[string]*runtime, len(channels))
	for _, channel := range channels {
		rctx, cancel := context.WithCancel(m.ctx)
		r := &runtime{channel: channel, cancel: cancel, manager: m, limiter: newTokenBucket(channel.RatePerSecond, channel.Burst, m.clock.Now()), failures: channel.ConsecutiveFailures, wake: make(chan struct{}, 1)}
		m.runtimes[channel.ID] = r
		m.schedulers.Add(1)
		go func() { defer m.schedulers.Done(); r.run(rctx) }()
	}
	return nil
}

func (m *Manager) Close(ctx context.Context) error {
	m.mu.Lock()
	if !m.running.Swap(false) {
		m.mu.Unlock()
		return nil
	}
	for _, r := range m.runtimes {
		r.cancel()
	}
	m.runtimes = map[string]*runtime{}
	if m.cancel != nil {
		m.cancel()
	}
	m.mu.Unlock()
	m.schedulers.Wait()
	m.maintenance.Wait()
	done := make(chan struct{})
	go func() { m.workers.Wait(); close(done) }()
	select {
	case <-done:
		m.workCancel()
		return nil
	case <-ctx.Done():
		m.workCancel()
		<-done
		return ctx.Err()
	}
}

func (m *Manager) Wake(channelIDs ...string) {
	if m.metrics != nil && len(channelIDs) > 0 {
		m.metrics.SchedulerWakeups.WithLabelValues("queue", "notify").Inc()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running.Load() {
		return
	}
	for _, id := range channelIDs {
		if r := m.runtimes[id]; r != nil {
			r.notify()
		}
	}
}

func (m *Manager) wakeAll() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runtimes {
		r.notify()
	}
}

func (m *Manager) signalLeaseChange() {
	select {
	case m.leaseWake <- struct{}{}:
	default:
	}
}

func (m *Manager) maintenanceLoop() {
	reconcile := time.NewTicker(time.Minute)
	defer reconcile.Stop()
	var timer *time.Timer
	var timerC <-chan time.Time
	resetLeaseTimer := func() {
		if timer != nil && !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		next, ok, err := m.store.NextLeaseExpiry(m.ctx)
		if err != nil {
			m.logger.Error("delivery lease schedule failed", "component", "queue", "error", err)
			next, ok = m.clock.Now().Add(5*time.Second), true
		}
		if !ok {
			timerC = nil
			return
		}
		delay := max(time.Duration(0), next.Sub(m.clock.Now()))
		if timer == nil {
			timer = time.NewTimer(delay)
		} else {
			timer.Reset(delay)
		}
		timerC = timer.C
	}
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	resetLeaseTimer()
	for {
		select {
		case <-m.ctx.Done():
			return
		case <-m.leaseWake:
			resetLeaseTimer()
		case <-timerC:
			if m.metrics != nil {
				m.metrics.SchedulerWakeups.WithLabelValues("queue", "recovery").Inc()
			}
			if count, err := m.store.RecoverExpired(m.ctx, m.clock.Now(), 1000, m.backoff); err != nil {
				m.logger.Error("delivery lease recovery failed", "component", "queue", "error", err)
			} else if count > 0 {
				m.logger.Warn("expired delivery leases recovered", "component", "queue", "count", count)
				m.wakeAll()
			}
			resetLeaseTimer()
		case <-reconcile.C:
			if m.metrics != nil {
				m.metrics.SchedulerWakeups.WithLabelValues("queue", "reconcile").Inc()
			}
			ids, err := m.store.DiscoverDue(m.ctx, m.clock.Now())
			if err != nil {
				m.logger.Error("delivery reconciliation failed", "component", "queue", "error", err)
				continue
			}
			m.Wake(ids...)
		}
	}
}

func (r *runtime) run(ctx context.Context) {
	var timer *time.Timer
	var timerC <-chan time.Time
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	backoff := 100 * time.Millisecond
	immediate := true
	for {
		if !immediate {
			select {
			case <-ctx.Done():
				return
			case <-r.wake:
				timerC = nil
			case <-timerC:
				timerC = nil
				if r.manager.metrics != nil {
					r.manager.metrics.SchedulerWakeups.WithLabelValues("queue", "timer").Inc()
				}
			}
		}
		immediate = false
		r.mu.Lock()
		capacity := r.channel.MaxConcurrency - r.inflight
		now := r.manager.clock.Now()
		allowed := r.limiter.take(now, capacity)
		tokenDelay := r.limiter.untilToken(now)
		r.mu.Unlock()
		if allowed <= 0 {
			if capacity > 0 {
				timer, timerC = resetTimer(timer, tokenDelay)
			}
			continue
		}
		lease := time.Duration(r.channel.TimeoutMS)*time.Millisecond + 30*time.Second
		if lease < 60*time.Second {
			lease = 60 * time.Second
		}
		if lease > 180*time.Second {
			lease = 180 * time.Second
		}
		items, err := r.manager.store.ClaimDue(ctx, r.channel.ID, r.manager.owner, allowed, now, now.Add(lease))
		unused := allowed
		if err == nil {
			unused -= len(items)
		}
		r.mu.Lock()
		r.limiter.refund(unused)
		r.mu.Unlock()
		if err != nil {
			if r.manager.metrics != nil {
				r.manager.metrics.SchedulerRuns.WithLabelValues("queue", "error").Inc()
			}
			if errors.Is(err, context.Canceled) && ctx.Err() != nil {
				return
			}
			r.manager.logger.Error("delivery claim failed", "component", "queue", "channel_id", r.channel.ID, "error", err)
			timer, timerC = resetTimer(timer, backoff)
			backoff = min(5*time.Second, backoff*2)
			continue
		}
		backoff = 100 * time.Millisecond
		if r.manager.metrics != nil {
			outcome := "idle"
			if len(items) > 0 {
				outcome = "work"
			}
			r.manager.metrics.SchedulerRuns.WithLabelValues("queue", outcome).Inc()
		}
		if len(items) > 0 {
			faultinject.Point("claim")
		}
		for _, item := range items {
			r.mu.Lock()
			r.inflight++
			r.mu.Unlock()
			r.manager.workers.Add(1)
			go r.work(item)
		}
		if len(items) > 0 {
			r.manager.signalLeaseChange()
			immediate = true
			continue
		}
		next, ok, err := r.manager.store.NextWake(ctx, r.channel.ID, now)
		if err != nil {
			r.manager.logger.Error("delivery schedule failed", "component", "queue", "channel_id", r.channel.ID, "error", err)
			timer, timerC = resetTimer(timer, backoff)
			backoff = min(5*time.Second, backoff*2)
			continue
		}
		if ok {
			timer, timerC = resetTimer(timer, max(time.Duration(0), next.Sub(now)))
		} else {
			timerC = nil
		}
	}
}

func (r *runtime) notify() {
	select {
	case r.wake <- struct{}{}:
	default:
	}
}

func resetTimer(timer *time.Timer, delay time.Duration) (*time.Timer, <-chan time.Time) {
	if delay < 0 {
		delay = 0
	}
	if timer == nil {
		timer = time.NewTimer(delay)
		return timer, timer.C
	}
	if !timer.Stop() {
		select {
		case <-timer.C:
		default:
		}
	}
	timer.Reset(delay)
	return timer, timer.C
}

func (r *runtime) work(item ClaimedDelivery) {
	defer r.manager.workers.Done()
	defer func() {
		r.mu.Lock()
		r.inflight--
		r.mu.Unlock()
		r.notify()
		r.manager.signalLeaseChange()
	}()
	faultinject.Point("send")
	result := r.send(item)
	r.completionMu.Lock()
	defer r.completionMu.Unlock()
	now := r.manager.clock.Now()
	retryable := r.retryable(result, item.RetryPolicy)
	completion := Completion{DeliveryID: item.ID, ChannelID: item.ChannelID, Kind: item.Kind, LeaseToken: item.LeaseToken, FinishedAt: now, HTTPStatus: result.HTTPStatus, ProviderMessageID: result.ProviderMessageID, ErrorCode: result.ProviderCode, ResponseExcerpt: result.ResponseExcerpt, Retryable: retryable}
	r.mu.Lock()
	candidate := runtimeHealth{failures: r.failures, retryableFailures: r.retryableFailures, circuitLevel: r.circuitLevel, lastSuccessPersist: r.lastSuccessPersist}
	r.mu.Unlock()
	if result.Err != nil {
		completion.ErrorMessage = result.Err.Error()
	}
	if result.Success {
		completion.Outcome, completion.HealthStatus = "success", "healthy"
		completion.PersistHealth = candidate.failures > 0 || candidate.lastSuccessPersist.IsZero() || !now.Before(candidate.lastSuccessPersist.Add(30*time.Second))
		if completion.PersistHealth {
			candidate.lastSuccessPersist = now
		}
		candidate.failures, candidate.retryableFailures, candidate.circuitLevel = 0, 0, 0
	} else if !retryable || item.AttemptNo >= item.MaxAttempts {
		completion.Outcome = "permanent_failure"
		if result.HTTPStatus == 401 || result.HTTPStatus == 403 {
			completion.HealthStatus = "error"
		} else {
			completion.HealthStatus = "degraded"
		}
		candidate.failures++
		completion.ConsecutiveFailures = candidate.failures
		if retryable {
			candidate.retryableFailures++
		} else {
			candidate.retryableFailures = 0
		}
		if result.HTTPStatus == 401 || result.HTTPStatus == 403 {
			completion.BlockedUntil = now.Add(30 * time.Second)
		}
		if item.RetryPolicy.RespectRetryAfter && result.RetryAfter > 0 {
			delay := min(result.RetryAfter, time.Duration(item.RetryPolicy.MaxRetryAfterSeconds)*time.Second)
			completion.BlockedUntil = now.Add(delay)
		}
		if item.RetryPolicy.CircuitBreakerEnabled && candidate.retryableFailures >= item.RetryPolicy.CircuitFailureThreshold {
			var block time.Duration
			block, candidate.circuitLevel = nextCircuitBlock(item.RetryPolicy, candidate.circuitLevel)
			completion.BlockedUntil = later(completion.BlockedUntil, now.Add(block))
		}
	} else {
		completion.Outcome, completion.HealthStatus = "retry", "degraded"
		delay := r.manager.backoff(item.AttemptNo, item.RetryPolicy)
		if item.RetryPolicy.RespectRetryAfter && result.RetryAfter > 0 {
			delay = min(result.RetryAfter, time.Duration(item.RetryPolicy.MaxRetryAfterSeconds)*time.Second)
		}
		completion.RetryAfter, completion.AvailableAt = now.Add(delay), now.Add(delay)
		candidate.failures++
		candidate.retryableFailures++
		completion.ConsecutiveFailures = candidate.failures
		if item.RetryPolicy.RespectRetryAfter && result.RetryAfter > 0 {
			completion.BlockedUntil = now.Add(delay)
		}
		if item.RetryPolicy.CircuitBreakerEnabled && candidate.retryableFailures >= item.RetryPolicy.CircuitFailureThreshold {
			var block time.Duration
			block, candidate.circuitLevel = nextCircuitBlock(item.RetryPolicy, candidate.circuitLevel)
			completion.BlockedUntil = later(completion.BlockedUntil, now.Add(block))
		}
	}
	completeCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	updated, err := r.manager.store.Complete(completeCtx, completion)
	if err != nil {
		r.manager.logger.Error("delivery completion failed", "component", "queue", "delivery_id", item.ID, "error", err)
		return
	}
	if !updated {
		r.manager.logger.Warn("stale delivery completion ignored", "component", "queue", "delivery_id", item.ID)
		return
	}
	faultinject.Point("complete")
	if r.manager.metrics != nil {
		r.manager.metrics.Deliveries.WithLabelValues(r.channel.ProviderType, completion.Outcome).Inc()
		r.manager.metrics.DeliveryDuration.WithLabelValues(r.channel.ProviderType).Observe(now.Sub(item.StartedAt).Seconds())
		if completion.Outcome == "retry" {
			r.manager.metrics.DeliveryRetries.WithLabelValues(r.channel.ProviderType, retryReason(result)).Inc()
		}
	}
	r.mu.Lock()
	r.failures, r.retryableFailures, r.circuitLevel, r.lastSuccessPersist = candidate.failures, candidate.retryableFailures, candidate.circuitLevel, candidate.lastSuccessPersist
	r.mu.Unlock()
	if r.manager.onCompleted != nil {
		r.manager.onCompleted(completion)
	}
}

func retryReason(result providers.SendResult) string {
	switch {
	case result.HTTPStatus == 429:
		return "rate_limited"
	case result.HTTPStatus >= 500:
		return "provider_5xx"
	case result.ProviderCode == "TIMEOUT":
		return "timeout"
	case result.ProviderCode == "NETWORK_ERROR":
		return "network"
	default:
		return "provider_error"
	}
}

func nextCircuitBlock(policy retrypolicy.Policy, level int) (time.Duration, int) {
	seconds := policy.CircuitBlockSeconds[min(level, len(policy.CircuitBlockSeconds)-1)]
	return time.Duration(seconds) * time.Second, level + 1
}

func later(left, right time.Time) time.Time {
	if left.Before(right) {
		return right
	}
	return left
}

func (r *runtime) send(item ClaimedDelivery) providers.SendResult {
	provider, err := r.manager.providers.Provider(r.channel.ProviderType)
	if err != nil {
		return providers.SendResult{ProviderCode: "PROVIDER_NOT_FOUND", Err: err}
	}
	values := map[string]string{}
	if r.channel.CipherVersion != 0 {
		values, err = r.manager.secrets.Decrypt(secrets.Ciphertext{Version: r.channel.CipherVersion, Nonce: r.channel.Nonce, Ciphertext: r.channel.Ciphertext}, secrets.ChannelAAD(r.channel.ID, r.channel.ProviderType))
		if err != nil {
			return providers.SendResult{ProviderCode: "SECRET_DECRYPT_FAILED", Err: errors.New("channel secret could not be decrypted")}
		}
	}
	config, err := provider.DecodeConfig([]byte(r.channel.ConfigJSON), values)
	if err != nil {
		return providers.SendResult{ProviderCode: "CONFIG_DECODE_FAILED", Err: err}
	}
	ctx, cancel := context.WithTimeout(r.manager.workCtx, time.Duration(r.channel.TimeoutMS)*time.Millisecond)
	defer cancel()
	if err := provider.ValidateConfig(ctx, config); err != nil {
		return providers.SendResult{ProviderCode: "CONFIG_INVALID", Err: err}
	}
	var payload any
	if err := json.Unmarshal([]byte(item.PayloadJSON), &payload); err != nil {
		return providers.SendResult{ProviderCode: "PAYLOAD_INVALID", Err: err}
	}
	return provider.Send(ctx, config, providers.RenderedPayload{Value: payload})
}

func (m *Manager) backoff(attempt int, policy retrypolicy.Policy) time.Duration {
	if attempt < 1 {
		attempt = 1
	}
	if attempt > len(policy.BackoffSeconds) {
		attempt = len(policy.BackoffSeconds)
	}
	base := time.Duration(policy.BackoffSeconds[attempt-1]) * time.Second
	if m.customJitter {
		return m.jitter(base)
	}
	return randomJitter(base, policy.JitterPercent)
}

func randomJitter(base time.Duration, percent int) time.Duration {
	if percent <= 0 {
		return base
	}
	var value [2]byte
	if _, err := rand.Read(value[:]); err != nil {
		return base
	}
	fraction := float64(uint16(value[0])<<8|uint16(value[1])) / float64(math.MaxUint16)
	return base + time.Duration(float64(base)*float64(percent)/100*fraction)
}

func (r *runtime) retryable(result providers.SendResult, policy retrypolicy.Policy) bool {
	switch result.ProviderCode {
	case "NETWORK_ERROR":
		return policy.RetryNetworkErrors
	case "TIMEOUT", "CONTEXT_DONE":
		return policy.RetryTimeouts
	case "RESPONSE_READ_FAILED":
		return policy.RetryResponseReadErrors
	}
	if strings.HasSuffix(result.ProviderCode, "_IO_ERROR") {
		return policy.RetryNetworkErrors
	}
	if r.channel.ProviderType != "smtp" && result.HTTPStatus != 0 && (result.HTTPStatus < 200 || result.HTTPStatus >= 300) {
		return policy.RetriesHTTPStatus(result.HTTPStatus)
	}
	return result.Retryable
}

func randomToken() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

type tokenBucket struct {
	rate, tokens float64
	burst        float64
	at           time.Time
}

func newTokenBucket(rate float64, burst int, now time.Time) *tokenBucket {
	return &tokenBucket{rate: rate, tokens: float64(burst), burst: float64(burst), at: now}
}
func (b *tokenBucket) take(now time.Time, max int) int {
	b.tokens = math.Min(b.burst, b.tokens+now.Sub(b.at).Seconds()*b.rate)
	b.at = now
	n := min(max, int(b.tokens))
	b.tokens -= float64(n)
	return n
}

func (b *tokenBucket) refund(count int) {
	if count > 0 {
		b.tokens = math.Min(b.burst, b.tokens+float64(count))
	}
}

func (b *tokenBucket) untilToken(now time.Time) time.Duration {
	b.tokens = math.Min(b.burst, b.tokens+now.Sub(b.at).Seconds()*b.rate)
	b.at = now
	if b.tokens >= 1 || b.rate <= 0 {
		return 0
	}
	return time.Duration(math.Ceil((1 - b.tokens) / b.rate * float64(time.Second)))
}

type Service struct {
	store    Store
	clock    clock.Clock
	ids      ids.Generator
	onChange func(...string)
}

func NewService(store Store, timeSource clock.Clock, generator ids.Generator) *Service {
	return &Service{store: store, clock: timeSource, ids: generator}
}
func (s *Service) SetOnChange(callback func(...string)) { s.onChange = callback }
func (s *Service) List(ctx context.Context, options ListOptions) (Page, error) {
	if options.Limit == 0 {
		options.Limit = 50
	}
	validStatus := options.Status == "" || slices.Contains([]string{"pending", "processing", "retry", "succeeded", "dead", "cancelled", "skipped"}, options.Status)
	validProvider := options.Provider == "" || (len(options.Provider) <= 64 && strings.IndexFunc(options.Provider, func(r rune) bool { return !(unicode.IsLower(r) || unicode.IsDigit(r) || r == '_') }) < 0)
	if options.Limit < 1 || options.Limit > 200 || !validStatus || !validProvider || len(options.Channel) > 128 || len(options.MessageID) > 128 || options.FromMS < 0 || options.ToMS < 0 || (options.FromMS > 0 && options.ToMS > 0 && options.FromMS > options.ToMS) {
		return Page{}, ErrInvalid
	}
	return s.store.List(ctx, options)
}
func (s *Service) Get(ctx context.Context, id string) (Delivery, error) { return s.store.Get(ctx, id) }
func (s *Service) Cancel(ctx context.Context, id string, actor Actor) error {
	return s.store.Cancel(ctx, id, actor, s.clock.Now())
}
func (s *Service) RetryNow(ctx context.Context, id string, actor Actor) error {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if err := s.store.RetryNow(ctx, id, actor, s.clock.Now()); err != nil {
		return err
	}
	if s.onChange != nil {
		s.onChange(item.ChannelID)
	}
	return nil
}
func (s *Service) Replay(ctx context.Context, id string, actor Actor) (string, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return "", err
	}
	newID, err := s.ids.New()
	if err != nil {
		return "", err
	}
	created, err := s.store.Replay(ctx, id, actor, s.clock.Now(), newID)
	if err == nil && s.onChange != nil {
		s.onChange(item.ChannelID)
	}
	return created, err
}
func (s *Service) Batch(ctx context.Context, ids []string, replay bool, actor Actor) ([]string, error) {
	if len(ids) < 1 || len(ids) > 100 {
		return nil, ErrInvalid
	}
	channels := map[string]struct{}{}
	if replay {
		for _, id := range ids {
			item, err := s.store.Get(ctx, id)
			if err != nil {
				return nil, err
			}
			channels[item.ChannelID] = struct{}{}
		}
	}
	created, err := s.store.Batch(ctx, ids, replay, actor, s.clock.Now(), s.ids.New)
	if err == nil && replay && s.onChange != nil {
		channelIDs := make([]string, 0, len(channels))
		for id := range channels {
			channelIDs = append(channelIDs, id)
		}
		s.onChange(channelIDs...)
	}
	return created, err
}
