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
	ErrNotFound      = errors.New("delivery not found")
	ErrConflict      = errors.New("delivery state conflict")
	ErrInvalid       = errors.New("invalid delivery operation")
	ErrStaleLease    = errors.New("stale delivery lease")
	ErrCommitUnknown = errors.New("queue transaction commit outcome unknown")
)

// Slot 在领取事务之前预留，避免节点离线时不断消耗任务尝试次数。
type Slot interface {
	ID() string
	Release()
	Send(context.Context, Channel, ClaimedDelivery) (providers.SendResult, int64, bool)
	Commit(Completion)
}
type Dispatcher interface {
	SyncChannels([]Channel)
	Reserve(group string, limit int, channel string, wake func()) []Slot
}

type Channel struct {
	ConfigVersion                int64
	AgentGroup                   string
	ID, ProviderType, ConfigJSON string
	Enabled                      bool
	IdleAtLoad                   bool // 载入通道时没有待领、重试或在途投递
	RatePerSecond                float64
	Burst, MaxConcurrency        int
	TimeoutMS                    int
	CipherVersion                int
	Nonce, Ciphertext            []byte
	ConsecutiveFailures          int
}

type ClaimRequest struct {
	ConfigVersion    int64
	AgentGroup       string
	AgentIDs         []string
	ChannelID, Owner string
	Limit            int
	Now, LeaseUntil  time.Time
}

type cycleStore interface {
	CompleteAndClaim(context.Context, []Completion, ClaimRequest) ([]ClaimedDelivery, error)
}

// 本地入箱没有远程调用的耗时，允许存储层将多个通道的短事务合并提交。
type groupedCycleStore interface {
	GroupedCycle(context.Context, []Completion, ClaimRequest) ([]ClaimedDelivery, error)
}

type ClaimedDelivery struct {
	slot                                                                                 Slot
	durationMS                                                                           int64
	ID, MessageID, ChannelID, Kind, ProviderType, PayloadJSON, LeaseToken, RetryPolicyID string
	AttemptNo, MaxAttempts                                                               int
	LeaseUntil, StartedAt                                                                time.Time
	RetryPolicy                                                                          retrypolicy.Policy
}

type Completion struct {
	ProviderDurationMS                                                        *int64
	DeliveryID, ChannelID, Kind, LeaseToken, Outcome, ErrorCode, ErrorMessage string
	MessageID                                                                 string
	ProviderMessageID, ResponseExcerpt                                        string
	HTTPStatus                                                                int
	Retryable                                                                 bool
	RetryAfter, AvailableAt, FinishedAt, BlockedUntil                         time.Time
	HealthStatus                                                              string
	ConsecutiveFailures                                                       int
	PersistHealth                                                             bool
}

type Attempt struct {
	AgentID            string     `json:"agent_id,omitempty"`
	ProviderDurationMS *int64     `json:"provider_duration_ms,omitempty"`
	ID                 string     `json:"id"`
	AttemptNo          int        `json:"attempt_no"`
	StartedAt          time.Time  `json:"started_at"`
	FinishedAt         *time.Time `json:"finished_at,omitempty"`
	DurationMS         *int64     `json:"duration_ms,omitempty"`
	Outcome            string     `json:"outcome"`
	Retryable          *bool      `json:"retryable,omitempty"`
	RetryAfterMS       *int64     `json:"retry_after_ms,omitempty"`
	HTTPStatus         *int       `json:"http_status,omitempty"`
	ProviderCode       string     `json:"provider_code,omitempty"`
	ProviderMessageID  string     `json:"provider_message_id,omitempty"`
	ErrorMessage       string     `json:"error_message,omitempty"`
	ResponseExcerpt    string     `json:"response_excerpt,omitempty"`
}

type Delivery struct {
	DeviceStatus       string     `json:"device_status,omitempty"`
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
	NextPendingExpiry(context.Context) (time.Time, bool, error)
	ExpirePendingBatch(context.Context, time.Time) (int, error)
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

// 批量写回必须原子提交，只有确定回滚后才能拆批重试。
type batchCompleter interface {
	CompleteBatch(context.Context, []Completion) error
}

type Jitter func(time.Duration) time.Duration

type Manager struct {
	reloadMu     sync.Mutex
	dispatcher   Dispatcher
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
	idle         map[string]Channel
	reloadWake   map[string]struct{}
	schedulers   sync.WaitGroup
	workers      sync.WaitGroup
	maintenance  sync.WaitGroup
	running      atomic.Bool
	leaseWake    chan struct{}
	expiryWake   chan struct{}
	onCompleted  func(Completion)
	onBatch      func(time.Time)
	metrics      *observability.Metrics
}

type runtime struct {
	waitingAgent  atomic.Bool
	slotReady     atomic.Bool
	ctx           context.Context
	configMu      sync.Mutex
	configVersion uint64
	config        any
	channel       Channel
	cancel        context.CancelFunc
	manager       *Manager
	limiter       *tokenBucket
	mu            sync.Mutex
	pending       []sendOutcome
	flushing      bool
	inflight      int
	health        runtimeHealth
	collected     chan struct{}
	wake          chan struct{}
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
	return &Manager{store: store, providers: registry, secrets: manager, clock: timeSource, ids: generator, logger: logger, jitter: jitter, customJitter: customJitter, owner: owner, runtimes: map[string]*runtime{}, leaseWake: make(chan struct{}, 1), expiryWake: make(chan struct{}, 1)}
}

func (m *Manager) SetDispatcher(d Dispatcher) { m.dispatcher = d }
func (m *Manager) AgentsChanged() {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, r := range m.runtimes {
		if r.waitingAgent.Load() {
			r.notify()
		}
	}
}
func (m *Manager) SetOnBatch(callback func(time.Time))       { m.onBatch = callback }
func (m *Manager) SetOnCompleted(callback func(Completion))  { m.onCompleted = callback }
func (m *Manager) SetMetrics(metrics *observability.Metrics) { m.metrics = metrics }

func (m *Manager) Start(ctx context.Context) error {
	if _, ok := m.store.(cycleStore); m.dispatcher != nil && !ok {
		return errors.New("agent dispatch requires remote queue storage")
	}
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
	m.maintenance.Go(m.maintenanceLoop)
	m.maintenance.Go(m.expiryLoop)
	return nil
}

func (m *Manager) Ready() bool { return m.running.Load() }

func (m *Manager) Reload(ctx context.Context) error {
	m.reloadMu.Lock()
	defer m.reloadMu.Unlock()
	// 读库期间沿用当前调度器。快照之后提交的任务可能属于新通道，
	// 记录收到的唤醒，在切换时一并交给新的调度器，避免等到下次定期对账。
	m.mu.Lock()
	m.reloadWake = make(map[string]struct{})
	m.mu.Unlock()
	channels, err := m.store.ListChannels(ctx)
	m.mu.Lock()
	defer m.mu.Unlock()
	woken := m.reloadWake
	m.reloadWake = nil
	if err != nil {
		return err
	}
	if !m.running.Load() {
		return nil
	}
	for _, old := range m.runtimes {
		old.cancel()
	}
	m.schedulers.Wait()
	if m.dispatcher != nil {
		m.dispatcher.SyncChannels(channels)
	}
	m.runtimes = make(map[string]*runtime)
	m.idle = nil
	for _, channel := range channels {
		if _, changed := woken[channel.ID]; channel.IdleAtLoad && !changed {
			if m.idle == nil {
				m.idle = make(map[string]Channel, len(channels))
			}
			m.idle[channel.ID] = channel
			continue
		}
		m.startChannelLocked(channel)
	}
	return nil
}

// 仅在持有 m.mu 且管理器运行时调用。空通道在首次唤醒时才创建令牌桶和调度协程。
func (m *Manager) startChannelLocked(channel Channel) {
	ctx, cancel := context.WithCancel(m.ctx)
	r := &runtime{ctx: ctx, channel: channel, cancel: cancel, manager: m, limiter: newTokenBucket(channel.RatePerSecond, channel.Burst, m.clock.Now()), health: runtimeHealth{failures: channel.ConsecutiveFailures}, wake: make(chan struct{}, 1)}
	m.runtimes[channel.ID] = r
	m.schedulers.Go(func() { r.run(ctx) })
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
	m.idle = nil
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
	if len(channelIDs) == 0 {
		return
	}
	m.signalExpiryChange()
	if m.metrics != nil {
		m.metrics.SchedulerWakeups.WithLabelValues("queue", "notify").Inc()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if !m.running.Load() {
		return
	}
	for _, id := range channelIDs {
		if m.reloadWake != nil {
			m.reloadWake[id] = struct{}{}
		}
		if r := m.runtimes[id]; r != nil {
			r.notify()
		} else if ch, ok := m.idle[id]; ok {
			delete(m.idle, id)
			m.startChannelLocked(ch)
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
	// 连续补领只触发一次租约核对，已安排的恢复定时器独立运行，不能被推迟。
	var recheck *time.Timer
	var recheckC <-chan time.Time
	defer func() {
		if recheck != nil {
			recheck.Stop()
		}
	}()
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
			if recheckC == nil {
				recheck, recheckC = resetTimer(recheck, 25*time.Millisecond)
			}
		case <-recheckC:
			recheckC = nil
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
				m.signalExpiryChange()
			}
			resetLeaseTimer()
		case <-reconcile.C:
			// 连接中断时，服务端可能在首次核对之后才完成提交，定期补查遗留租约。
			resetLeaseTimer()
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
		// 满载通道由写回协程释放名额后唤醒。节点归还名额时通道曾确认有到期任务，
		// 直接尝试领取；事务仍检查时效、权限和熔断状态。空领会把名额转给下一位。
		r.mu.Lock()
		full := r.inflight >= r.channel.MaxConcurrency
		r.mu.Unlock()
		if full {
			continue
		}
		r.waitingAgent.Store(false)
		if r.remote() && !r.slotReady.Swap(false) {
			now := r.manager.clock.Now()
			next, ok, err := r.manager.store.NextWake(ctx, r.channel.ID, now)
			if err != nil {
				if ctx.Err() != nil {
					return
				}
				r.manager.logger.Error("remote schedule failed", "error", err)
				timer, timerC = resetTimer(timer, backoff)
				backoff = min(5*time.Second, backoff*2)
				continue
			}
			if !ok {
				continue
			}
			if next.After(now) {
				timer, timerC = resetTimer(timer, next.Sub(now))
				continue
			}
		}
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
		lease := r.leaseDuration()
		started := time.Now()
		req := ClaimRequest{ChannelID: r.channel.ID, Owner: r.manager.owner, Limit: allowed, Now: now, LeaseUntil: now.Add(lease)}
		var items []ClaimedDelivery
		var err error
		if r.remote() {
			// 在 Reserve 前设置标记，覆盖检查与节点上线同时发生的情况。
			r.waitingAgent.Store(true)
			slots := r.reserve(&req, r.slotAvailable)
			store := r.manager.store.(cycleStore)
			if len(slots) == 0 {
				r.mu.Lock()
				r.limiter.refund(allowed)
				r.mu.Unlock()
				// 节点上线或空位释放会主动唤醒通道。过期清理由全局调度器负责。
				continue
			}
			r.waitingAgent.Store(false)
			items, err = claimReserved(ctx, store, nil, req, slots)
		} else if grouped, ok := r.manager.store.(groupedCycleStore); ok && r.channel.ProviderType == "notifyrelay" {
			items, err = grouped.GroupedCycle(ctx, nil, req)
		} else {
			items, err = r.manager.store.ClaimDue(ctx, req.ChannelID, req.Owner, req.Limit, req.Now, req.LeaseUntil)
		}
		r.observeStage("claim", started)
		unused := allowed
		if err == nil {
			unused -= len(items)
		}
		r.mu.Lock()
		r.limiter.refund(unused)
		r.mu.Unlock()
		if err != nil {
			if errors.Is(err, ErrCommitUnknown) {
				// 首次领取可能已提交，且没有 worker 启动来唤醒空闲的租约恢复器。
				r.manager.signalLeaseChange()
			}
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
			r.mu.Lock()
			r.launchLocked(items)
			full = r.inflight >= r.channel.MaxConcurrency
			r.mu.Unlock()
			if full {
				continue
			}
			// 本地领取未满时先查下一次到期时间，避免为剩余名额再开一次空写事务。
			// 远程领取还受节点名额限制，继续由下一轮在预留前检查到期时间。
			if r.remote() || len(items) == allowed {
				immediate = true
				continue
			}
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

func (r *runtime) leaseDuration() time.Duration {
	return min(180*time.Second, max(60*time.Second, time.Duration(r.channel.TimeoutMS)*time.Millisecond+30*time.Second))
}

// 持锁预留整批名额，确保快速返回的任务看到完整并发数。
func (r *runtime) launchLocked(items []ClaimedDelivery) {
	faultinject.Point("claim")
	r.inflight += len(items)
	r.manager.workers.Add(len(items))
	for _, item := range items {
		go r.work(item)
	}
	r.manager.signalLeaseChange()
}

func (r *runtime) slotAvailable() {
	r.slotReady.Store(true)
	r.notify()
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

type sendOutcome struct {
	item     ClaimedDelivery
	result   providers.SendResult
	finished time.Time
}

func (r *runtime) observeStage(stage string, started time.Time) {
	if m := r.manager.metrics; m != nil {
		m.QueueStage.WithLabelValues(stage).Observe(time.Since(started).Seconds())
	}
}

func (r *runtime) remote() bool {
	return r.manager.dispatcher != nil && r.channel.ProviderType != "notifyrelay"
}

func (r *runtime) work(item ClaimedDelivery) {
	defer r.manager.workers.Done()
	faultinject.Point("send")
	started := time.Now()
	var result providers.SendResult
	if item.slot == nil {
		result = r.send(item)
	} else {
		known := true
		result, item.durationMS, known = item.slot.Send(r.manager.workCtx, r.channel, item)
		item.slot.Release()
		if !known {
			// 已下发但回执丢失时保留 processing，只能由原租约超时恢复，不能立即重复发送。
			r.mu.Lock()
			r.inflight--
			r.mu.Unlock()
			r.notify()
			r.manager.signalLeaseChange()
			return
		}
	}
	r.observeStage("send", started)
	r.mu.Lock()
	if r.pending == nil {
		r.pending = make([]sendOutcome, 0, r.inflight)
	}
	r.pending = append(r.pending, sendOutcome{item, result, r.manager.clock.Now()})
	if r.flushing {
		if r.collected != nil && len(r.pending) == r.inflight {
			close(r.collected)
			r.collected = nil
		}
		r.mu.Unlock()
		return
	}
	// 首个完成的 worker 负责排空本通道结果，关闭或热更新时仍由 workers 等待它。
	// 未提交结果占用原有名额，避免写库变慢时无限堆积或提前绕过熔断。
	r.flushing = true
	for len(r.pending) > 0 {
		// 每轮都允许同时返回的请求合并，避免一轮出现慢请求后持续碎化成小批。
		if len(r.pending) < r.inflight {
			collected := make(chan struct{})
			r.collected = collected
			r.mu.Unlock()
			select {
			case <-collected:
			case <-time.After(2 * time.Millisecond):
			}
			r.mu.Lock()
			r.collected = nil
		}
		batch := r.pending
		r.pending = nil
		r.mu.Unlock()
		started := time.Now()
		next := r.flush(batch)
		r.observeStage("complete", started)
		r.mu.Lock()
		r.inflight -= len(batch)
		if len(next) > 0 {
			if r.pending == nil {
				// 写回期间没有其他完成项，补领任务可复用本批缓冲。
				// 先清掉旧载荷和执行器引用，避免长时间滞留。
				clear(batch)
				r.pending = batch[:0]
			}
			r.launchLocked(next)
		} else {
			r.manager.signalLeaseChange()
		}
		if r.inflight < r.channel.MaxConcurrency {
			r.notify()
		}
	}
	r.flushing = false
	r.mu.Unlock()
}

// 只有写回协程访问健康状态。先在副本上依次计算熔断和重试，提交成功后才生效。
func (r *runtime) flush(batch []sendOutcome) []ClaimedDelivery {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if store, ok := r.manager.store.(batchCompleter); ok && (r.remote() || len(batch) > 1 || r.channel.MaxConcurrency > 1) {
		candidate := r.health
		items := make([]Completion, len(batch))
		for i, out := range batch {
			items[i] = r.classify(out, &candidate)
		}
		next, err := r.commitBatch(ctx, store, items)
		if err == nil {
			r.health = candidate
			// 统计失效通知先入队，避免在大批投递事件填满订阅缓冲区时丢失。
			r.batchCompleted(items[len(items)-1].FinishedAt)
			for i, item := range items {
				r.completed(batch[i], item)
			}
			return next
		}
		// 提交应答丢失时，原批及补领任务可能已经持久化。禁止确认或拆批重试，
		// 未完成的租约由恢复协程接管。
		if errors.Is(err, ErrCommitUnknown) {
			// 旧批可能已转为等待重试，此时不会经过 completed 的到期调度。
			r.manager.signalExpiryChange()
			r.manager.logger.Warn("delivery commit uncertain", "component", "queue", "channel_id", r.channel.ID, "error", err)
			return nil
		}
		// 整批已回滚，跳过失效租约后必须基于实际提交顺序重算后续结果。
		if !errors.Is(err, ErrStaleLease) {
			r.manager.logger.Warn("delivery batch failed", "component", "queue", "error", err)
		}
	}
	var last time.Time
	for _, out := range batch {
		candidate := r.health
		completion := r.classify(out, &candidate)
		updated, err := r.manager.store.Complete(ctx, completion)
		if err != nil {
			if errors.Is(err, ErrCommitUnknown) && completion.Outcome == "retry" {
				r.manager.signalExpiryChange()
			}
			r.manager.logger.Error("delivery completion failed", "component", "queue", "delivery_id", out.item.ID, "error", err)
			continue
		}
		if !updated {
			r.manager.logger.Warn("stale delivery completion ignored", "component", "queue", "delivery_id", out.item.ID)
			continue
		}
		r.health = candidate
		r.completed(out, completion)
		last = completion.FinishedAt
	}
	r.batchCompleted(last)
	return nil
}

func (r *runtime) batchCompleted(at time.Time) {
	if !at.IsZero() && r.manager.onBatch != nil {
		r.manager.onBatch(at)
	}
}

// 普通领取和写回补领共用同一组节点容量。按预留顺序写入尝试记录并绑定执行器。
func (r *runtime) reserve(req *ClaimRequest, wake func()) []Slot {
	req.AgentGroup, req.ConfigVersion = r.channel.AgentGroup, r.channel.ConfigVersion
	slots := r.manager.dispatcher.Reserve(req.AgentGroup, req.Limit, req.ChannelID, wake)
	req.Limit = len(slots)
	req.AgentIDs = make([]string, len(slots))
	for i, slot := range slots {
		req.AgentIDs[i] = slot.ID()
	}
	return slots
}

func claimReserved(ctx context.Context, store cycleStore, batch []Completion, req ClaimRequest, slots []Slot) ([]ClaimedDelivery, error) {
	items, err := store.CompleteAndClaim(ctx, batch, req)
	if err != nil {
		items = nil
	}
	for i, slot := range slots {
		if i < len(items) {
			items[i].slot = slot
		} else {
			slot.Release()
		}
	}
	return items, err
}

func (r *runtime) commitBatch(ctx context.Context, store batchCompleter, batch []Completion) ([]ClaimedDelivery, error) {
	// 只复用本批仍在 inflight 中的名额。调度器只能领取剩余空位，
	// 即使部分请求先完成，两条路径预留的并发名额也不会重叠。
	cycle, ok := store.(cycleStore)
	if !ok || r.ctx.Err() != nil {
		return nil, store.CompleteBatch(ctx, batch)
	}
	r.mu.Lock()
	now := r.manager.clock.Now()
	allowed := r.limiter.take(now, len(batch))
	r.mu.Unlock()
	if allowed == 0 {
		return nil, store.CompleteBatch(ctx, batch)
	}
	// 热更新或停机时取消补领，已发送的结果仍由独立的写回上下文提交。
	cycleCtx, cancel := context.WithTimeout(r.ctx, 5*time.Second)
	defer cancel()
	req := ClaimRequest{ChannelID: r.channel.ID, Owner: r.manager.owner, Limit: allowed, Now: now, LeaseUntil: now.Add(r.leaseDuration())}
	var next []ClaimedDelivery
	var err error
	if r.remote() {
		// 无容量时只写回。释放本批通道名额后由调度器负责登记等待，避免空队列长期占用等待表。
		slots := r.reserve(&req, nil)
		if len(slots) > 0 {
			next, err = claimReserved(cycleCtx, cycle, batch, req, slots)
		}
	} else if grouped, ok := store.(groupedCycleStore); ok && r.channel.ProviderType == "notifyrelay" {
		next, err = grouped.GroupedCycle(cycleCtx, batch, req)
	} else {
		next, err = cycle.CompleteAndClaim(cycleCtx, batch, req)
	}
	if err != nil {
		next = nil
	}
	r.mu.Lock()
	r.limiter.refund(allowed - len(next))
	r.mu.Unlock()
	if req.Limit == 0 {
		return nil, store.CompleteBatch(ctx, batch)
	}
	if err == nil && r.manager.metrics != nil {
		r.manager.metrics.CombinedCycles.Inc()
		r.manager.metrics.RefillClaims.Add(float64(len(next)))
	}
	if err != nil && !errors.Is(err, ErrStaleLease) && !errors.Is(err, ErrCommitUnknown) {
		if r.ctx.Err() == nil {
			r.manager.logger.Warn("claim during completion failed", "component", "queue", "channel_id", r.channel.ID, "error", err)
		}
		return nil, store.CompleteBatch(ctx, batch)
	}
	return next, err
}

func (r *runtime) classify(out sendOutcome, candidate *runtimeHealth) Completion {
	item, result, now := out.item, out.result, out.finished
	retryable := r.retryable(result, item.RetryPolicy)
	completion := Completion{DeliveryID: item.ID, MessageID: item.MessageID, ChannelID: item.ChannelID, Kind: item.Kind, LeaseToken: item.LeaseToken, FinishedAt: now, HTTPStatus: result.HTTPStatus, ProviderMessageID: result.ProviderMessageID, ErrorCode: result.ProviderCode, ResponseExcerpt: result.ResponseExcerpt, Retryable: retryable}
	if item.slot != nil {
		// 只保留耗时，回调持有结果时不应连带保留整条载荷和租约。
		duration := item.durationMS
		completion.ProviderDurationMS = &duration
	}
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
	return completion
}

func (r *runtime) completed(out sendOutcome, completion Completion) {
	item, result, now := out.item, out.result, out.finished
	if completion.Outcome == "retry" {
		if r.ctx.Err() != nil {
			// 热更新后，旧调度器的在途投递仍可完成。重试要交给当前通道安排。
			r.manager.Wake(r.channel.ID)
		} else {
			r.manager.signalExpiryChange()
		}
	}
	if item.slot != nil {
		item.slot.Commit(completion)
	}
	faultinject.Point("complete")
	if r.manager.metrics != nil {
		r.manager.metrics.Deliveries.WithLabelValues(r.channel.ProviderType, completion.Outcome).Inc()
		r.manager.metrics.DeliveryDuration.WithLabelValues(r.channel.ProviderType).Observe(now.Sub(item.StartedAt).Seconds())
		if completion.Outcome == "retry" {
			r.manager.metrics.DeliveryRetries.WithLabelValues(r.channel.ProviderType, retryReason(result)).Inc()
		}
	}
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

// 每个通道运行实例持有自己的只读配置。全局代理和私网策略也可独立热更新，
// 所以每次取当前 Provider，并且只在相同注册表版本下复用成功解码的配置。
func (r *runtime) loadConfig(ctx context.Context, provider providers.Provider, version uint64) (any, providers.SendResult) {
	r.configMu.Lock()
	defer r.configMu.Unlock()
	if r.configVersion == version && r.config != nil {
		return r.config, providers.SendResult{}
	}
	values, err := r.decodeSecrets()
	if err != nil {
		return nil, providers.SendResult{ProviderCode: "SECRET_DECRYPT_FAILED", Err: errors.New("channel secret could not be decrypted")}
	}
	config, err := provider.DecodeConfig([]byte(r.channel.ConfigJSON), values)
	if err != nil {
		return nil, providers.SendResult{ProviderCode: "CONFIG_DECODE_FAILED", Err: err}
	}
	if err := provider.ValidateConfig(ctx, config); err != nil {
		return nil, providers.SendResult{ProviderCode: "CONFIG_INVALID", Err: err}
	}
	r.configVersion, r.config = version, config
	return config, providers.SendResult{}
}

func (r *runtime) send(item ClaimedDelivery) providers.SendResult {
	provider, version, err := r.manager.providers.Snapshot(r.channel.ProviderType)
	if err != nil {
		return providers.SendResult{ProviderCode: "PROVIDER_NOT_FOUND", Err: err}
	}
	ctx, cancel := context.WithTimeout(r.manager.workCtx, time.Duration(r.channel.TimeoutMS)*time.Millisecond)
	defer cancel()
	config, failure := r.loadConfig(ctx, provider, version)
	if failure.Err != nil {
		return failure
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
	validStatus := options.Status == "" || slices.Contains([]string{"backlog", "succeeded_or_dead", "pending", "processing", "retry", "succeeded", "dead", "cancelled", "skipped"}, options.Status)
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

func (r *runtime) decodeSecrets() (map[string]string, error) {
	if r.channel.CipherVersion == 0 {
		return map[string]string{}, nil
	}
	return r.manager.secrets.Decrypt(secrets.Ciphertext{Version: r.channel.CipherVersion, Nonce: r.channel.Nonce, Ciphertext: r.channel.Ciphertext}, secrets.ChannelAAD(r.channel.ID, r.channel.ProviderType))
}
