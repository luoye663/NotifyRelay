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
	"time"
	"unicode"

	"github.com/yourname/notifyrelay/internal/clock"
)

var (
	ErrInvalid  = errors.New("invalid management query")
	ErrNotFound = errors.New("management resource not found")
	ErrConflict = errors.New("management resource conflict")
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
	Cursor                    *Cursor
	Limit                     int
	Query, Status, Level      string
	Source, RouteKey, Channel string
	Provider, Actor, Action   string
	Resource                  string
	FromMS, ToMS              int64
}

type Message struct {
	ID            string     `json:"id"`
	RequestID     string     `json:"request_id"`
	Source        string     `json:"source"`
	RouteKey      string     `json:"route_key"`
	Title         string     `json:"title"`
	Content       string     `json:"content"`
	ContentFormat string     `json:"content_format"`
	Level         string     `json:"level"`
	URL           string     `json:"url"`
	Status        string     `json:"status"`
	Tags          any        `json:"tags"`
	Metadata      any        `json:"metadata"`
	MatchedRules  any        `json:"matched_rules"`
	ScheduledAt   *time.Time `json:"scheduled_at,omitempty"`
	ExpiresAt     *time.Time `json:"expires_at,omitempty"`
	CreatedAt     *time.Time `json:"created_at,omitempty"`
	UpdatedAt     *time.Time `json:"updated_at,omitempty"`
	Deliveries    any        `json:"deliveries,omitempty"`
	DigestTargets any        `json:"digest_targets,omitempty"`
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

type Dashboard struct {
	Ingest          map[string]int64 `json:"ingest"`
	Deliveries      map[string]int64 `json:"deliveries"`
	Pending         int64            `json:"pending"`
	OldestPendingAt *time.Time       `json:"oldest_pending_at,omitempty"`
	Channels        any              `json:"channels"`
	DatabaseBytes   int64            `json:"database_bytes"`
	WALBytes        int64            `json:"wal_bytes"`
	DiskFreeBytes   uint64           `json:"disk_free_bytes"`
	Warnings        any              `json:"warnings"`
}

type Settings struct {
	RetentionDays           int      `json:"retention_days"`
	BacklogWarningThreshold int      `json:"backlog_warning_threshold"`
	Timezone                string   `json:"timezone"`
	AllowPrivateWebhook     bool     `json:"allow_private_webhook_targets"`
	OutboundProxyConfigured bool     `json:"outbound_proxy_configured"`
	Effective               []string `json:"effective"`
	RestartRequired         []string `json:"restart_required"`
	OutboundProxyURL        string   `json:"outbound_proxy_url,omitempty"`
	ClearOutboundProxy      bool     `json:"clear_outbound_proxy,omitempty"`
}

type Actor struct{ ID, RequestID, IPAddress string }

type Store interface {
	Messages(context.Context, ListOptions) (Page[Message], error)
	Message(context.Context, string) (Message, error)
	CancelMessage(context.Context, string, Actor, time.Time) error
	AuditLogs(context.Context, ListOptions) (Page[AuditLog], error)
	Dashboard(context.Context, time.Time) (Dashboard, error)
	Settings(context.Context) (Settings, error)
	UpdateSettings(context.Context, Settings, Actor, time.Time) (Settings, error)
}

type Service struct {
	store Store
	clock clock.Clock
}

func New(store Store, timeSource clock.Clock) *Service {
	return &Service{store: store, clock: timeSource}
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
	if len([]rune(filters.Query)) > 200 || !validRange(filters) || !validOptional(filters.Status, []string{"accepted", "routed", "aggregated", "no_route", "completed", "partial", "failed", "cancelled"}, 32) || !validOptional(filters.Level, []string{"debug", "info", "success", "warning", "error", "critical"}, 16) || len(filters.Source) > 256 || len(filters.RouteKey) > 256 {
		return Page[Message]{}, ErrInvalid
	}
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
func (s *Service) Dashboard(ctx context.Context) (Dashboard, error) {
	return s.store.Dashboard(ctx, s.clock.Now())
}
func (s *Service) Settings(ctx context.Context) (Settings, error) { return s.store.Settings(ctx) }
func (s *Service) UpdateSettings(ctx context.Context, value Settings, actor Actor) (Settings, error) {
	if value.RetentionDays < 1 || value.RetentionDays > 3650 || value.BacklogWarningThreshold < 100 || value.BacklogWarningThreshold > 10000000 {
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
	return s.store.UpdateSettings(ctx, value, actor, s.clock.Now())
}
