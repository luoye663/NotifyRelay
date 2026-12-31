// Package digest closes aggregation buckets into durable system deliveries.
package digest

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

var (
	ErrNotFound = errors.New("digest bucket not found")
	ErrConflict = errors.New("digest bucket state conflict")
	ErrInvalid  = errors.New("invalid digest operation")
)

const (
	ClaimLimit   = 50
	DefaultLease = 30 * time.Second
	ClaimGrace   = time.Second
)

type Claim struct {
	ID, LeaseToken string
}

type TemplateSnapshot struct {
	ID      string
	Version int
	Draft   templates.Draft
}

type ChannelSnapshot struct {
	ID, Name, ProviderType, ConfigJSON string
	ConfigVersion, MaxAttempts         int
}

type Work struct {
	ID, LeaseToken, RouteTargetID, RuleID, AggregationKey string
	WindowStart, WindowEnd                                time.Time
	ItemCount, StoredCount, DroppedCount, Priority        int
	MaxAttemptsOverride                                   *int
	Channel                                               ChannelSnapshot
	Template, DigestTemplate                              TemplateSnapshot
	Items                                                 []templates.TemplateMessage
}

type Output struct {
	MessageID, DeliveryID, RequestID, RouteKey, Title, Content, Level string
	TagsJSON, MetadataJSON, MatchedRulesJSON                          string
	ScheduledAt, CreatedAt                                            time.Time
	ChannelID, TemplateID, ChannelName, ProviderType                  string
	ChannelConfigVersion, TemplateVersion, Priority                   int
	PayloadJSON, PayloadHash                                          string
	MaxAttempts                                                       int
}

type Bucket struct {
	ID               string                      `json:"id"`
	RouteTargetID    string                      `json:"route_target_id"`
	ChannelID        string                      `json:"channel_id"`
	ChannelName      string                      `json:"channel_name"`
	TemplateID       string                      `json:"template_id"`
	AggregationKey   string                      `json:"aggregation_key"`
	Status           string                      `json:"status"`
	LastError        string                      `json:"last_error,omitempty"`
	OutputMessageID  string                      `json:"output_message_id,omitempty"`
	OutputDeliveryID string                      `json:"output_delivery_id,omitempty"`
	WindowStart      time.Time                   `json:"window_start"`
	WindowEnd        time.Time                   `json:"window_end"`
	CreatedAt        time.Time                   `json:"created_at"`
	UpdatedAt        time.Time                   `json:"updated_at"`
	ItemCount        int                         `json:"item_count"`
	StoredCount      int                         `json:"stored_count"`
	DroppedCount     int                         `json:"dropped_count"`
	MaxItems         int                         `json:"max_items"`
	Items            []templates.TemplateMessage `json:"items,omitempty"`
}

type Dashboard struct {
	operations.Sample
	RawItemCount     int     `json:"raw_item_count"`
	OutputDeliveries int     `json:"output_deliveries"`
	CompressionRatio float64 `json:"compression_ratio"`
}

type Actor struct{ ID, RequestID, IPAddress string }

type Store interface {
	ClaimDue(context.Context, string, int, time.Time, time.Time) ([]Claim, error)
	NextAction(context.Context) (Schedule, bool, error)
	LoadClaim(context.Context, Claim) (Work, error)
	Complete(context.Context, Claim, Output) (bool, error)
	MarkError(context.Context, Claim, string, time.Time) (bool, error)
	RecoverExpired(context.Context, time.Time, int) (int, error)
	List(context.Context, string, int) ([]Bucket, error)
	Get(context.Context, string) (Bucket, error)
	Close(context.Context, string, Actor, time.Time) error
	Retry(context.Context, string, Actor, time.Time) error
	Dashboard(context.Context) (Dashboard, error)
}

type Schedule struct {
	At      time.Time
	Recover bool
}

type Flusher struct {
	store     Store
	engine    *templates.Engine
	providers *providers.Registry
	clock     clock.Clock
	ids       ids.Generator
	logger    *slog.Logger
	owner     string
	lease     time.Duration
	ctx       context.Context
	cancel    context.CancelFunc
	mu        sync.Mutex
	done      chan struct{}
	running   atomic.Bool
	metrics   *observability.Metrics
	wake      chan struct{}
	onOutput  func(string)
}

func (f *Flusher) SetMetrics(metrics *observability.Metrics) { f.metrics = metrics }

func NewFlusher(store Store, engine *templates.Engine, registry *providers.Registry, timeSource clock.Clock, generator ids.Generator, logger *slog.Logger) *Flusher {
	owner, err := randomToken()
	if err != nil {
		owner = fmt.Sprintf("digest-%d", time.Now().UnixNano())
	}
	return &Flusher{store: store, engine: engine, providers: registry, clock: timeSource, ids: generator, logger: logger, owner: owner, lease: DefaultLease, wake: make(chan struct{}, 1)}
}

func (f *Flusher) SetOnOutput(callback func(string)) { f.onOutput = callback }

func (f *Flusher) Notify() {
	if f.metrics != nil {
		f.metrics.SchedulerWakeups.WithLabelValues("digest", "notify").Inc()
	}
	select {
	case f.wake <- struct{}{}:
	default:
	}
}

func (f *Flusher) Start(ctx context.Context) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.running.Load() {
		return nil
	}
	if _, err := f.store.RecoverExpired(ctx, f.clock.Now(), 1000); err != nil {
		return err
	}
	f.ctx, f.cancel = context.WithCancel(ctx)
	f.done = make(chan struct{})
	f.running.Store(true)
	go f.run(f.ctx, f.done)
	return nil
}

func (f *Flusher) Ready() bool { return f.running.Load() }

func (f *Flusher) Close(ctx context.Context) error {
	f.mu.Lock()
	done := f.done
	cancel := f.cancel
	if done == nil {
		f.mu.Unlock()
		return nil
	}
	if cancel != nil {
		cancel()
	}
	f.mu.Unlock()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (f *Flusher) run(ctx context.Context, done chan struct{}) {
	defer func() {
		f.mu.Lock()
		f.running.Store(false)
		close(done)
		f.mu.Unlock()
	}()
	reconcile := time.NewTicker(time.Minute)
	defer reconcile.Stop()
	var timer *time.Timer
	var timerC <-chan time.Time
	triggered := true
	backoff := 100 * time.Millisecond
	defer func() {
		if timer != nil {
			timer.Stop()
		}
	}()
	for {
		if triggered {
			triggered = false
			action, ok, err := f.store.NextAction(ctx)
			if err != nil {
				if f.metrics != nil {
					f.metrics.SchedulerRuns.WithLabelValues("digest", "error").Inc()
				}
				if !contextEnded(ctx, err) {
					f.logger.Error("digest schedule failed", "component", "digest", "error", err)
				}
				timer, timerC = resetDigestTimer(timer, backoff)
				backoff = min(5*time.Second, backoff*2)
			} else if !ok {
				if f.metrics != nil {
					f.metrics.SchedulerRuns.WithLabelValues("digest", "idle").Inc()
				}
				timerC = nil
				backoff = 100 * time.Millisecond
			} else if delay := action.At.Sub(f.clock.Now()); delay > 0 {
				timer, timerC = resetDigestTimer(timer, delay)
				backoff = 100 * time.Millisecond
			} else {
				if action.Recover {
					if f.metrics != nil {
						f.metrics.SchedulerRuns.WithLabelValues("digest", "recovery").Inc()
					}
					if _, err := f.store.RecoverExpired(ctx, f.clock.Now(), 1000); err != nil && !contextEnded(ctx, err) {
						f.logger.Error("digest lease recovery failed", "component", "digest", "error", err)
						timer, timerC = resetDigestTimer(timer, backoff)
						backoff = min(5*time.Second, backoff*2)
						continue
					}
				} else if _, err := f.FlushOnce(ctx); err != nil && !contextEnded(ctx, err) {
					f.logger.Error("digest flush failed", "component", "digest", "error", err)
					timer, timerC = resetDigestTimer(timer, backoff)
					backoff = min(5*time.Second, backoff*2)
					continue
				} else if f.metrics != nil {
					f.metrics.SchedulerRuns.WithLabelValues("digest", "work").Inc()
				}
				backoff = 100 * time.Millisecond
				triggered = true
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-f.wake:
			triggered = true
		case <-timerC:
			timerC = nil
			if f.metrics != nil {
				f.metrics.SchedulerWakeups.WithLabelValues("digest", "timer").Inc()
			}
			triggered = true
		case <-reconcile.C:
			if f.metrics != nil {
				f.metrics.SchedulerWakeups.WithLabelValues("digest", "reconcile").Inc()
			}
			triggered = true
		}
	}
}

func resetDigestTimer(timer *time.Timer, delay time.Duration) (*time.Timer, <-chan time.Time) {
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

func (f *Flusher) FlushOnce(ctx context.Context) (int, error) {
	now := f.clock.Now()
	claims, err := f.store.ClaimDue(ctx, f.owner, ClaimLimit, now, now.Add(f.lease))
	if err != nil {
		return 0, err
	}
	for _, claim := range claims {
		if err := ctx.Err(); err != nil {
			return len(claims), err
		}
		if err := f.process(ctx, claim); err != nil && !contextEnded(ctx, err) {
			f.logger.Warn("digest bucket moved to error", "component", "digest", "bucket_id", claim.ID, "error", err)
		}
		if err := ctx.Err(); err != nil {
			return len(claims), err
		}
	}
	return len(claims), nil
}

func (f *Flusher) process(ctx context.Context, claim Claim) error {
	work, err := f.store.LoadClaim(ctx, claim)
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	digestContext := templates.DigestContext{Key: work.AggregationKey, WindowStart: work.WindowStart, WindowEnd: work.WindowEnd, TotalCount: work.ItemCount, StoredCount: work.StoredCount, DroppedCount: work.DroppedCount, Items: work.Items}
	summary, err := f.engine.RenderDigest(work.DigestTemplate.ID, work.DigestTemplate.Version, work.DigestTemplate.Draft, digestContext)
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	now := f.clock.Now()
	messageID, err := f.ids.New()
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	deliveryID, err := f.ids.New()
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	level := highestLevel(work.Items)
	title := fmt.Sprintf("Digest %s", work.AggregationKey)
	message := templates.TemplateMessage{ID: messageID, Title: title, Content: summary.Body, ContentFormat: "text", Level: level, Source: "system:digest", RouteKey: work.AggregationKey, Metadata: map[string]any{"digest_bucket_id": work.ID, "total_count": work.ItemCount, "stored_count": work.StoredCount, "dropped_count": work.DroppedCount}, CreatedAt: now, ScheduledAt: work.WindowEnd}
	output, err := f.engine.Render(work.Template.ID, work.Template.Version, work.Template.Draft, message)
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	provider, err := f.providers.Provider(work.Channel.ProviderType)
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	config := map[string]any{}
	decoder := json.NewDecoder(strings.NewReader(work.Channel.ConfigJSON))
	decoder.UseNumber()
	if err := decoder.Decode(&config); err != nil {
		return f.fail(ctx, claim, errors.New("channel public configuration is invalid"))
	}
	payload, err := provider.Render(ctx, providers.RenderInput{Message: message, Config: config}, providers.CompiledTemplate{Value: output})
	if err != nil {
		return f.fail(ctx, claim, err)
	}
	raw, err := json.Marshal(payload.Value)
	if err != nil || len(raw) > templates.HardOutputBytes {
		if err == nil {
			err = errors.New("rendered payload exceeds limit")
		}
		return f.fail(ctx, claim, err)
	}
	hash := sha256.Sum256(raw)
	tags, _ := json.Marshal([]string{"system:digest"})
	metadata, _ := json.Marshal(message.Metadata)
	matched, _ := json.Marshal([]string{work.RuleID})
	maxAttempts := work.Channel.MaxAttempts
	if work.MaxAttemptsOverride != nil {
		maxAttempts = *work.MaxAttemptsOverride
	}
	completed, err := f.store.Complete(ctx, claim, Output{MessageID: messageID, DeliveryID: deliveryID, RequestID: "digest:" + work.ID, RouteKey: work.AggregationKey, Title: title, Content: summary.Body, Level: level, TagsJSON: string(tags), MetadataJSON: string(metadata), MatchedRulesJSON: string(matched), ScheduledAt: work.WindowEnd, CreatedAt: now, ChannelID: work.Channel.ID, TemplateID: work.Template.ID, ChannelName: work.Channel.Name, ProviderType: work.Channel.ProviderType, ChannelConfigVersion: work.Channel.ConfigVersion, TemplateVersion: work.Template.Version, Priority: work.Priority, PayloadJSON: string(raw), PayloadHash: hex.EncodeToString(hash[:]), MaxAttempts: maxAttempts})
	if err != nil {
		return err
	}
	if !completed {
		return nil
	}
	if f.metrics != nil {
		f.metrics.DigestMessages.Add(float64(work.ItemCount))
	}
	if f.onOutput != nil {
		f.onOutput(work.Channel.ID)
	}
	return nil
}

func (f *Flusher) fail(ctx context.Context, claim Claim, cause error) error {
	if contextEnded(ctx, cause) {
		return cause
	}
	now := f.clock.Now()
	failCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, markErr := f.store.MarkError(failCtx, claim, safeError(cause), now)
	if markErr != nil {
		return errors.Join(cause, markErr)
	}
	return cause
}

func contextEnded(ctx context.Context, err error) bool {
	return ctx.Err() != nil && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded))
}

func safeError(err error) string {
	if err == nil {
		return "digest rendering failed"
	}
	value := err.Error()
	if len(value) > 1000 {
		value = value[:1000]
	}
	return value
}

func highestLevel(items []templates.TemplateMessage) string {
	rank := map[string]int{"debug": 0, "info": 1, "success": 2, "warning": 3, "error": 4, "critical": 5}
	result := "info"
	for _, item := range items {
		if rank[item.Level] > rank[result] {
			result = item.Level
		}
	}
	return result
}

func randomToken() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(value[:]), nil
}

type Service struct {
	dashboard operations.Statistic[Dashboard]
	store     Store
	clock     clock.Clock
	onChange  func()
}

func (s *Service) SetOnChange(callback func()) { s.onChange = callback }

func NewService(store Store, timeSource clock.Clock) *Service {
	return &Service{store: store, clock: timeSource}
}
func (s *Service) List(ctx context.Context, status string, limit int) ([]Bucket, error) {
	if status != "" && status != "open" && status != "processing" && status != "error" && status != "flushed" {
		return nil, ErrInvalid
	}
	if limit < 1 || limit > 200 {
		limit = 50
	}
	return s.store.List(ctx, status, limit)
}
func (s *Service) Get(ctx context.Context, id string) (Bucket, error) { return s.store.Get(ctx, id) }
func (s *Service) Close(ctx context.Context, id string, actor Actor) error {
	if err := s.store.Close(ctx, id, actor, s.clock.Now()); err != nil {
		return err
	}
	if s.onChange != nil {
		s.onChange()
	}
	return nil
}
func (s *Service) Retry(ctx context.Context, id string, actor Actor) error {
	if err := s.store.Retry(ctx, id, actor, s.clock.Now()); err != nil {
		return err
	}
	if s.onChange != nil {
		s.onChange()
	}
	return nil
}
func (s *Service) Dashboard(ctx context.Context) (Dashboard, error) {
	value, sample, err := s.dashboard.Get(ctx, s.clock, func(ctx context.Context, _ time.Time) (Dashboard, error) {
		return s.store.Dashboard(ctx)
	})
	value.Sample = sample
	return value, err
}
