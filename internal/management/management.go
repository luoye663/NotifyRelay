// Package management implements read-oriented administration use cases.
package management

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/config"
	"github.com/luoye663/NotifyRelay/internal/domain"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/retrypolicy"
)

var (
	ErrPushWSS     = errors.New("invalid WSS settings")
	ErrPushAddress = errors.New("invalid push public address")
	ErrInvalid     = errors.New("invalid management query")
	ErrNotFound    = errors.New("management resource not found")
	ErrConflict    = errors.New("management resource conflict")
)

type Cursor struct {
	TimeMS int64  `json:"t"`
	ID     string `json:"i"`
}

func EncodeCursor(cursor Cursor) string {
	value, _ := json.Marshal(cursor)
	return base64.RawURLEncoding.EncodeToString(value)
}

func DecodeCursor(value string) (*Cursor, error) {
	if value == "" {
		return nil, nil
	}
	decoded, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(decoded) > 256 {
		return nil, ErrInvalid
	}
	var cursor Cursor
	decoder := json.NewDecoder(strings.NewReader(string(decoded)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&cursor) != nil || decoder.Decode(&struct{}{}) != io.EOF || cursor.TimeMS <= 0 || cursor.ID == "" || len(cursor.ID) > 128 || strings.TrimSpace(cursor.ID) != cursor.ID || strings.IndexFunc(cursor.ID, unicode.IsControl) >= 0 {
		return nil, ErrInvalid
	}
	return &cursor, nil
}

type Page[T any] struct {
	Items      []T    `json:"items"`
	NextCursor string `json:"next_cursor,omitempty"`
}

type ListOptions struct {
	Cursor                       *Cursor
	Limit                        int
	Query, Status, Level, Origin string
	Source, RouteKey, Channel    string
	Provider, Actor, Action      string
	Resource                     string
	FromMS, ToMS                 int64
}

type Message struct {
	ID            string           `json:"id"`
	TokenName     string           `json:"token_name"`
	CallerIP      string           `json:"caller_ip"`
	RequestID     string           `json:"request_id"`
	Source        string           `json:"source"`
	GroupKey      string           `json:"group_key,omitempty"`
	RouteKey      string           `json:"route_key"`
	Title         string           `json:"title"`
	Content       string           `json:"content"`
	ContentFormat string           `json:"content_format"`
	Level         string           `json:"level"`
	URL           string           `json:"url"`
	Status        string           `json:"status"`
	Tags          any              `json:"tags"`
	Metadata      any              `json:"metadata"`
	MatchedRules  any              `json:"matched_rules"`
	ScheduledAt   *time.Time       `json:"scheduled_at,omitempty"`
	ExpiresAt     *time.Time       `json:"expires_at,omitempty"`
	CreatedAt     *time.Time       `json:"created_at,omitempty"`
	UpdatedAt     *time.Time       `json:"updated_at,omitempty"`
	Deliveries    any              `json:"deliveries,omitempty"`
	Attempts      []map[string]any `json:"attempts,omitempty"`
	DigestTargets any              `json:"digest_targets,omitempty"`

	// 仅列表返回汇总，详情直接提供逐条投递与尝试记录。
	DeliverySummary *domain.DeliverySummary `json:"delivery_summary,omitempty"`
}

type AuditLog struct {
	ID           string    `json:"id"`
	ActorType    string    `json:"actor_type"`
	ActorID      string    `json:"actor_id,omitempty"`
	Action       string    `json:"action"`
	ResourceType string    `json:"resource_type"`
	ResourceID   string    `json:"resource_id,omitempty"`
	RequestID    string    `json:"request_id,omitempty"`
	IPAddress    string    `json:"ip_address,omitempty"`
	Summary      any       `json:"summary"`
	CreatedAt    time.Time `json:"created_at"`
}

type TrendBucket struct {
	StartMS    int64 `json:"start_ms"`
	Ingest     int64 `json:"ingest"`
	NoRoute    int64 `json:"no_route"`
	Deliveries int64 `json:"deliveries"`
	Succeeded  int64 `json:"succeeded"`
	Dead       int64 `json:"dead"`
}

type Trends struct {
	operations.Sample
	FromMS  int64         `json:"from_ms"`
	ToMS    int64         `json:"to_ms"`
	Buckets []TrendBucket `json:"buckets"`
}

type Dashboard struct {
	operations.Sample
	DatabaseDriver          string           `json:"database_driver"`
	RecentFailures          []map[string]any `json:"recent_failures"`
	Ingest                  map[string]int64 `json:"ingest"`
	Deliveries              map[string]int64 `json:"deliveries"`
	Pending                 int64            `json:"pending"`
	OldestPendingAt         *time.Time       `json:"oldest_pending_at,omitempty"`
	Channels                any              `json:"channels"`
	DatabaseBytes           int64            `json:"database_bytes"`
	WALBytes                int64            `json:"wal_bytes"`
	DiskFreeBytes           uint64           `json:"disk_free_bytes"`
	StorageProtected        bool             `json:"storage_protected"`
	StorageProtectionReason string           `json:"storage_protection_reason,omitempty"`
	Warnings                any              `json:"warnings"`
	EffectiveSettings       map[string]any   `json:"effective_settings,omitempty"`
}

type Settings struct {
	SiteTitle             string `json:"site_title"`
	SiteDescription       string `json:"site_description"`
	IngestMemoryBudgetMiB int    `json:"ingest_memory_budget_mib"`
	UpdateInterval        int    `json:"update_check_interval_minutes"`
	AgentWSSInnerTLS      bool   `json:"agent_wss_inner_tls"`
	PushTransportMode     string `json:"push_transport_mode"`
	PushWSSURL            string `json:"push_wss_url"`
	PushWSSInnerTLS       bool   `json:"push_wss_inner_tls"`
	PushWSSMaxHeartbeat   int    `json:"push_wss_max_heartbeat"`
	PushEnabled           bool   `json:"push_enabled"`
	PushPublicAddr        string `json:"push_public_addr"`
	// RetentionDays and BacklogWarningThreshold only read stage-11 JSON and
	// requests. New responses persist the explicit stage-12 fields below.
	RetentionDays                int                `json:"retention_days,omitempty"`
	BacklogWarningThreshold      int                `json:"backlog_warning_threshold,omitempty"`
	CompletedDays                int                `json:"completed_days"`
	DeadDays                     int                `json:"dead_days"`
	AuditDays                    int                `json:"audit_days"`
	RuntimeSampleIntervalSeconds int                `json:"runtime_sample_interval_seconds"`
	RuntimeHistoryRetentionHours int                `json:"runtime_history_retention_hours"`
	MaxPendingDeliveries         int                `json:"max_pending_deliveries"`
	MaxOpenDigestBuckets         int                `json:"max_open_digest_buckets"`
	MaxDatabaseBytes             int64              `json:"max_database_bytes"`
	MinFreeDiskBytes             uint64             `json:"min_free_disk_bytes"`
	MinFreeDiskPercent           float64            `json:"min_free_disk_percent"`
	Timezone                     string             `json:"timezone"`
	AllowPrivateWebhook          bool               `json:"allow_private_webhook_targets"`
	UseOutboundProxy             bool               `json:"use_outbound_proxy"`
	OutboundProxyConfigured      bool               `json:"outbound_proxy_configured"`
	TurnstileEnabled             bool               `json:"turnstile_enabled"`
	TurnstileSiteKey             string             `json:"turnstile_site_key,omitempty"`
	TurnstileSecretKey           string             `json:"turnstile_secret_key,omitempty"`
	TurnstileSecretConfigured    bool               `json:"turnstile_secret_configured"`
	TurnstileClearSecret         bool               `json:"turnstile_clear_secret,omitempty"`
	TokenRevealTTLSeconds        int                `json:"token_reveal_ttl_seconds"`
	Effective                    []string           `json:"effective"`
	RestartRequired              []string           `json:"restart_required"`
	OutboundProxyURL             string             `json:"outbound_proxy_url,omitempty"`
	RetryPolicy                  retrypolicy.Policy `json:"retry_policy"`
}

type Actor struct{ ID, RequestID, IPAddress string }

func (s Settings) Public() Settings {
	s.TurnstileSecretKey = ""
	s.TurnstileClearSecret = false
	return s
}

type Store interface {
	Messages(context.Context, ListOptions) (Page[Message], error)
	Message(context.Context, string) (Message, error)
	CancelMessage(context.Context, string, Actor, time.Time) error
	AuditLogs(context.Context, ListOptions) (Page[AuditLog], error)
	Dashboard(context.Context, time.Time) (Dashboard, error)
	Trends(context.Context, time.Time, time.Duration) (Trends, error)
	Settings(context.Context) (Settings, error)
	UpdateSettings(context.Context, Settings, Actor, time.Time) (Settings, error)
}

type Service struct {
	IngestBudget      *operations.IngestBudget
	AgentPush         bool
	store             Store
	clock             clock.Clock
	settingsWriteMu   sync.Mutex
	settingsMu        sync.Mutex
	settings          Settings
	settingsSet       bool
	prepareSettings   func(Settings) (func(bool), error)
	onSettingsChanged func(context.Context, Settings) error
	Disk              *operations.DiskMonitor
	dashboard         operations.Statistic[Dashboard]
	trends            map[time.Duration]*operations.Statistic[Trends]
}

func New(store Store, timeSource clock.Clock) *Service {
	// 只有管理 API 支持的四个范围进入缓存，互不阻塞，也不会随任意时间参数增长。
	return &Service{store: store, clock: timeSource, trends: map[time.Duration]*operations.Statistic[Trends]{
		time.Hour: {}, 6 * time.Hour: {}, 24 * time.Hour: {}, 7 * 24 * time.Hour: {},
	}}
}

// SetPrepareSettings 注册需要先预留资源、再随数据库提交或回滚的运行时设置。
func (s *Service) SetPrepareSettings(prepare func(Settings) (func(bool), error)) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	s.prepareSettings = prepare
}

func (s *Service) SetOnSettingsChanged(callback func(context.Context, Settings) error) {
	s.settingsMu.Lock()
	s.onSettingsChanged = callback
	s.settingsMu.Unlock()
}

func validRange(filters ListOptions) bool {
	return filters.FromMS >= 0 && filters.ToMS >= 0 && (filters.FromMS == 0 || filters.ToMS == 0 || filters.FromMS <= filters.ToMS)
}

func validOptional(value string, allowed []string, max int) bool {
	return value == "" || (len(value) <= max && slices.Contains(allowed, value))
}

func validIdentifier(value string, max int) bool {
	if value == "" {
		return true
	}
	if len(value) > max {
		return false
	}
	for _, r := range value {
		if !(unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-' || r == '.' || r == ':') {
			return false
		}
	}
	return true
}

func options(cursor string, limit int) (ListOptions, error) {
	if limit == 0 {
		limit = 50
	}
	if limit < 1 || limit > 200 {
		return ListOptions{}, ErrInvalid
	}
	decoded, err := DecodeCursor(cursor)
	return ListOptions{Cursor: decoded, Limit: limit}, err
}

func (s *Service) Messages(ctx context.Context, cursor string, limit int, filters ListOptions) (Page[Message], error) {
	opts, err := options(cursor, limit)
	if err != nil {
		return Page[Message]{}, err
	}
	if !utf8.ValidString(filters.RouteKey) || utf8.RuneCountInString(filters.RouteKey) > 256 || !utf8.ValidString(filters.Source) || utf8.RuneCountInString(filters.Source) > 256 {
		return Page[Message]{}, ErrInvalid
	}
	if !validOptional(filters.Origin, []string{"external", "internal"}, 16) || len([]rune(filters.Query)) > 200 || !validRange(filters) || !validOptional(filters.Status, []string{"accepted", "routed", "aggregated", "no_route", "completed", "partial", "failed", "cancelled"}, 32) || !validOptional(filters.Level, []string{"debug", "info", "success", "warning", "error", "critical"}, 16) {
		return Page[Message]{}, ErrInvalid
	}
	opts.Origin = filters.Origin
	opts.Query, opts.Status, opts.Level, opts.Source, opts.RouteKey, opts.FromMS, opts.ToMS = strings.TrimSpace(filters.Query), filters.Status, filters.Level, filters.Source, filters.RouteKey, filters.FromMS, filters.ToMS
	return s.store.Messages(ctx, opts)
}
func (s *Service) Message(ctx context.Context, id string) (Message, error) {
	return s.store.Message(ctx, id)
}
func (s *Service) CancelMessage(ctx context.Context, id string, actor Actor) error {
	return s.store.CancelMessage(ctx, id, actor, s.clock.Now())
}
func (s *Service) AuditLogs(ctx context.Context, cursor string, limit int, filters ListOptions) (Page[AuditLog], error) {
	opts, err := options(cursor, limit)
	if err != nil {
		return Page[AuditLog]{}, err
	}
	if !validRange(filters) || !validOptional(filters.Actor, []string{"admin", "api_token", "system"}, 16) || !validIdentifier(filters.Action, 128) || !validIdentifier(filters.Resource, 64) {
		return Page[AuditLog]{}, ErrInvalid
	}
	opts.Actor, opts.Action, opts.Resource, opts.FromMS, opts.ToMS = filters.Actor, filters.Action, filters.Resource, filters.FromMS, filters.ToMS
	return s.store.AuditLogs(ctx, opts)
}

func (s *Service) Trends(ctx context.Context, history time.Duration) (Trends, error) {
	cache := s.trends[history]
	if cache == nil {
		return s.store.Trends(ctx, s.clock.Now(), history)
	}
	value, sample, err := cache.Get(ctx, s.clock, func(ctx context.Context, at time.Time) (Trends, error) {
		return s.store.Trends(ctx, at, history)
	})
	value.Sample = sample
	return value, err
}

func (s *Service) Dashboard(ctx context.Context) (Dashboard, error) {
	value, sample, err := s.dashboard.Get(ctx, s.clock, s.store.Dashboard)
	if err != nil {
		return Dashboard{}, err
	}
	value.Sample = sample
	// 限额和磁盘保护取当前设置及监视器的最新读数，独立于历史数据采样。
	settings, err := s.Settings(ctx)
	if err != nil {
		return Dashboard{}, err
	}
	if s.Disk != nil {
		disk := s.Disk.Snapshot()
		value.DatabaseBytes, value.WALBytes, value.DiskFreeBytes = disk.DatabaseBytes, disk.WALBytes, disk.FreeBytes
		protection := operations.EvaluateStorage(disk, settings.MaxDatabaseBytes, settings.MinFreeDiskBytes, settings.MinFreeDiskPercent)
		value.StorageProtected, value.StorageProtectionReason = protection.Critical, protection.Reason
	}
	value.EffectiveSettings = map[string]any{"max_pending_deliveries": settings.MaxPendingDeliveries, "max_open_digest_buckets": settings.MaxOpenDigestBuckets, "max_database_bytes": settings.MaxDatabaseBytes, "min_free_disk_bytes": settings.MinFreeDiskBytes, "min_free_disk_percent": settings.MinFreeDiskPercent}
	if value.Pending >= int64(settings.MaxPendingDeliveries) {
		if warnings, ok := value.Warnings.([]map[string]any); ok {
			value.Warnings = append(slices.Clip(warnings), map[string]any{"action": "queue.backlog.warning", "summary_json": "{\"code\":\"QUEUE_BACKLOG\"}"})
		}
	}
	return value, nil
}
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	s.settingsMu.Lock()
	defer s.settingsMu.Unlock()
	if s.settingsSet {
		return s.settings, nil
	}
	value, err := s.store.Settings(ctx)
	if err == nil {
		s.settings, s.settingsSet = value, true
	}
	return value, err
}
func (s *Service) UpdateSettings(ctx context.Context, value Settings, actor Actor) (Settings, error) {
	value.SiteTitle = strings.TrimSpace(value.SiteTitle)
	value.SiteDescription = strings.TrimSpace(value.SiteDescription)
	if utf8.RuneCountInString(value.SiteTitle) > 64 || utf8.RuneCountInString(value.SiteDescription) > 256 {
		return Settings{}, ErrInvalid
	}
	if n := value.IngestMemoryBudgetMiB; n != 0 && (n < 16 || n > 4096) {
		return Settings{}, ErrInvalid
	}
	value.PushPublicAddr = strings.TrimSpace(value.PushPublicAddr)
	value.PushWSSURL = strings.TrimSpace(value.PushWSSURL)
	if value.PushTransportMode == "" && value.PushWSSMaxHeartbeat == 0 {
		value.PushTransportMode, value.PushWSSInnerTLS, value.PushWSSMaxHeartbeat = "tcp", true, 60
	}
	mode := value.PushTransportMode
	if mode != "tcp" && mode != "auto" && mode != "wss" || value.PushWSSMaxHeartbeat < 30 || value.PushWSSMaxHeartbeat > 1200 ||
		((value.PushEnabled && !s.AgentPush && mode != "tcp" || value.PushWSSURL != "") && !config.ValidWSSURL(value.PushWSSURL)) {
		return Settings{}, ErrPushWSS
	}
	if (value.PushEnabled && !s.AgentPush && mode != "wss" || value.PushPublicAddr != "") && !config.ValidPushAddress(value.PushPublicAddr, true) {
		return Settings{}, ErrPushAddress
	}
	if value.RetryPolicy.IsZero() {
		value.RetryPolicy = retrypolicy.Default()
	}
	if value.CompletedDays == 0 {
		value.CompletedDays = value.RetentionDays
	}
	if value.MaxPendingDeliveries == 0 {
		value.MaxPendingDeliveries = value.BacklogWarningThreshold
	}
	if value.DeadDays == 0 {
		value.DeadDays = 30
	}
	if value.AuditDays == 0 {
		value.AuditDays = 90
	}
	if value.RuntimeSampleIntervalSeconds == 0 {
		value.RuntimeSampleIntervalSeconds = 15
	}
	if value.RuntimeHistoryRetentionHours == 0 {
		value.RuntimeHistoryRetentionHours = 168
	}
	if value.MaxOpenDigestBuckets == 0 {
		value.MaxOpenDigestBuckets = 10000
	}
	if value.MaxDatabaseBytes == 0 {
		value.MaxDatabaseBytes = 5 << 30
	}
	if value.MinFreeDiskBytes == 0 {
		value.MinFreeDiskBytes = 2 << 30
	}
	if value.MinFreeDiskPercent == 0 {
		value.MinFreeDiskPercent = 10
	}
	if value.TokenRevealTTLSeconds == 0 {
		value.TokenRevealTTLSeconds = 120
	}
	maxRuntimeSamples := value.RuntimeHistoryRetentionHours * 3600 / value.RuntimeSampleIntervalSeconds
	if value.UpdateInterval < 0 || value.UpdateInterval > 10080 || value.CompletedDays < 1 || value.CompletedDays > 3650 || value.DeadDays < 1 || value.DeadDays > 3650 || value.AuditDays < 1 || value.AuditDays > 3650 || value.RuntimeSampleIntervalSeconds < 5 || value.RuntimeSampleIntervalSeconds > 300 || value.RuntimeHistoryRetentionHours < 1 || value.RuntimeHistoryRetentionHours > 720 || maxRuntimeSamples > 500000 || value.MaxPendingDeliveries < 100 || value.MaxPendingDeliveries > 10000000 || value.MaxOpenDigestBuckets < 1 || value.MaxOpenDigestBuckets > 1000000 || value.MaxDatabaseBytes < 1<<20 || value.MinFreeDiskBytes < 1<<20 || value.MinFreeDiskPercent <= 0 || value.MinFreeDiskPercent > 100 || value.TokenRevealTTLSeconds < 30 || value.TokenRevealTTLSeconds > 900 || value.RetryPolicy.Validate() != nil {
		return Settings{}, ErrInvalid
	}
	if _, err := time.LoadLocation(value.Timezone); err != nil {
		return Settings{}, ErrInvalid
	}
	if value.OutboundProxyURL != "" {
		parsed, err := url.Parse(value.OutboundProxyURL)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" || parsed.User != nil {
			return Settings{}, ErrInvalid
		}
	}
	value.TurnstileSiteKey = strings.TrimSpace(value.TurnstileSiteKey)
	value.TurnstileSecretKey = strings.TrimSpace(value.TurnstileSecretKey)
	if len(value.TurnstileSiteKey) > 256 || len(value.TurnstileSecretKey) > 256 {
		return Settings{}, ErrInvalid
	}
	if value.TurnstileEnabled && (value.TurnstileSiteKey == "" || (!value.TurnstileSecretConfigured && value.TurnstileSecretKey == "")) {
		return Settings{}, ErrInvalid
	}
	value.RetentionDays, value.BacklogWarningThreshold = 0, 0
	// 预留、保存和切换按写入顺序串行执行。停服时要等设备和回执退出，
	// 此时不持有设置缓存锁，避免阻塞普通消息接入和 HTTP 探活。
	s.settingsWriteMu.Lock()
	defer s.settingsWriteMu.Unlock()
	if s.IngestBudget != nil && !s.IngestBudget.Snapshot().Editable {
		previous, err := s.Settings(ctx)
		if err != nil {
			return Settings{}, err
		}
		if previous.IngestMemoryBudgetMiB != value.IngestMemoryBudgetMiB {
			return Settings{}, ErrInvalid
		}
	}
	s.settingsMu.Lock()
	prepare, callback := s.prepareSettings, s.onSettingsChanged
	s.settingsMu.Unlock()
	var finish func(bool)
	if prepare != nil {
		var err error
		finish, err = prepare(value)
		if err != nil {
			return Settings{}, err
		}
	}
	updated, err := s.store.UpdateSettings(ctx, value, actor, s.clock.Now())
	if finish != nil {
		finish(err == nil)
	}
	if err != nil {
		return Settings{}, err
	}
	s.settingsMu.Lock()
	s.settings, s.settingsSet = updated, true
	if s.IngestBudget != nil {
		s.IngestBudget.Apply(updated.IngestMemoryBudgetMiB)
	}
	s.settingsMu.Unlock()
	if callback != nil {
		if callbackErr := callback(ctx, updated); callbackErr != nil {
			return Settings{}, callbackErr
		}
	}
	s.dashboard.Invalidate()
	return updated, nil
}
