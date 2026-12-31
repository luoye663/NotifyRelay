// Package ingest validates, routes, renders, and durably writes inbound messages.
package ingest

import (
	"errors"
	"fmt"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/domain"
	"github.com/luoye663/NotifyRelay/internal/routing"
)

const (
	QueueCapacity       = 8192
	MaxBatchMessages    = 500
	MaxSingleBody       = 1 << 20
	MaxBatchBody        = 10 << 20
	MaxInternalMessages = 200
	MaxInternalCommands = 200
	BatchWait           = 2 * time.Millisecond
)

var (
	ErrClosed               = errors.New("ingest writer is closed")
	ErrOverloaded           = errors.New("ingest queue is overloaded")
	ErrValidation           = errors.New("message validation failed")
	ErrIdempotencyConflict  = errors.New("idempotency key conflict")
	ErrNoRoute              = errors.New("no route matched")
	ErrPermission           = errors.New("direct channel permission denied")
	ErrDirectScope          = fmt.Errorf("%w: messages:send:direct required", ErrPermission)
	ErrRoutesAndDirectScope = fmt.Errorf("%w: messages:send:routes-and-direct required", ErrPermission)
	ErrChannelArchived      = errors.New("channel is archived")
	ErrDirectTemplate       = errors.New("no enabled template for direct delivery")
	ErrProtected            = errors.New("ingest protection active")
	ErrDigestWindowClosed   = errors.New("digest window is no longer open")
	ErrTemplateRender       = errors.New("template render failed")
	ErrChannelDisabled      = errors.New("channel is disabled")
	ErrNotFound             = errors.New("message not found")
)

type MessageInput struct {
	Title           string         `json:"title"`
	Content         string         `json:"content"`
	ContentFormat   string         `json:"content_format"`
	Level           string         `json:"level"`
	Source          string         `json:"source"`
	GroupKey        string         `json:"group_key,omitempty"`
	RouteKey        string         `json:"route_key"`
	URL             string         `json:"url"`
	Tags            []string       `json:"tags"`
	Metadata        map[string]any `json:"metadata"`
	IdempotencyKey  string         `json:"idempotency_key"`
	ScheduledAt     *time.Time     `json:"scheduled_at"`
	ExpiresAt       *time.Time     `json:"expires_at"`
	ChannelIDs      []string       `json:"channel_ids,omitempty"`
	AlsoApplyRoutes *bool          `json:"also_apply_routes,omitempty"`
}

type Options struct{ AlsoApplyRoutes bool }
type Command struct {
	Memory               *Reservation
	queuedAt             time.Time
	acceptedAt           time.Time
	sequence             uint64
	Auth                 auth.TokenMetadata
	Inputs               []MessageInput
	Atomic               bool
	Options              Options
	RequestID            string
	CallerIP             string
	HeaderIdempotencyKey string
	ResultCh             chan Result
}
type MessageResult struct {
	MessageID         string `json:"message_id"`
	Status            string `json:"status"`
	DeliveryCount     int    `json:"delivery_count"`
	DigestTargetCount int    `json:"digest_target_count"`
	Deduplicated      bool   `json:"deduplicated"`
}
type Result struct {
	Messages []MessageResult `json:"messages,omitempty"`
	Err      error           `json:"-"`
}

type Normalized struct {
	MessageInput
	AlsoApplyRoutes bool
	Scheduled       time.Time
	Created         time.Time
	IdempotencyHash string
	MetadataJSON    string
}

type Delivery struct {
	ID                       string
	Target                   routing.Target
	PayloadJSON, PayloadHash string
	MaxAttempts              int
}
type Digest struct {
	ID                     string
	Target                 routing.Target
	AggregationKey         string
	WindowStart, WindowEnd time.Time
}
type PreparedMessage struct {
	ID, RequestID              string
	Input                      Normalized
	MatchedRules               []string
	TagsJSON, MatchedRulesJSON string
	Deliveries                 []Delivery
	Digests                    []Digest
	Status                     string
}
type PreparedCommand struct {
	Auth     auth.TokenMetadata
	CallerIP string
	Messages []PreparedMessage
	Results  []MessageResult
	Err      error
}

type DeliverySummary = domain.DeliverySummary

type MessageStatus struct {
	MessageID         string          `json:"message_id"`
	Status            string          `json:"status"`
	DeliveryCount     int             `json:"delivery_count"`
	DeliverySummary   DeliverySummary `json:"delivery_summary"`
	DigestTargetCount int             `json:"digest_target_count"`
	CreatedAt         time.Time       `json:"created_at"`
	UpdatedAt         time.Time       `json:"updated_at"`
}
