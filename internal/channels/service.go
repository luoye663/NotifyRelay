// Package channels implements channel configuration and lifecycle management.
package channels

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/secrets"
)

var (
	ErrVersionConflict   = errors.New("channel configuration changed")
	ErrShortIDTaken      = errors.New("channel short ID already in use")
	ErrShortIDInvalid    = errors.New("invalid channel short ID")
	ErrUnpaired          = errors.New("device not paired")
	ErrNotFound          = errors.New("channel not found")
	ErrArchived          = errors.New("channel is archived")
	ErrProviderImmutable = errors.New("provider type is immutable")
	ErrInvalid           = errors.New("channel input is invalid")
)

var shortIDPattern = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

type Channel struct {
	AgentGroups                                   []string
	ID, ShortID, Name, ProviderType               string
	ProviderSchemaVersion, ConfigVersion          int
	Enabled                                       bool
	Config                                        map[string]any
	RatePerSecond                                 float64
	Burst, MaxConcurrency, TimeoutMS, MaxAttempts int
	Health                                        Health
	CreatedAt, UpdatedAt                          time.Time
	ArchivedAt                                    *time.Time
	Secret                                        *EncryptedSecrets
}

type Health struct {
	Status              string     `json:"status"`
	ConsecutiveFailures int        `json:"consecutive_failures"`
	BlockedUntil        *time.Time `json:"blocked_until,omitempty"`
	LastTestAt          *time.Time `json:"last_test_at,omitempty"`
	LastSuccessAt       *time.Time `json:"last_success_at,omitempty"`
	LastErrorAt         *time.Time `json:"last_error_at,omitempty"`
	LastErrorCode       string     `json:"last_error_code,omitempty"`
	LastErrorMessage    string     `json:"last_error_message,omitempty"`
}

type EncryptedSecrets struct {
	Version    int
	Nonce      []byte
	Ciphertext []byte
	UpdatedAt  time.Time
}

type SecretState struct {
	IsSet  bool   `json:"is_set"`
	Masked string `json:"masked"`
}

type Summary struct {
	ID           string     `json:"id"`
	ShortID      string     `json:"short_id"`
	Name         string     `json:"name"`
	ProviderType string     `json:"provider_type"`
	Enabled      bool       `json:"enabled"`
	ArchivedAt   *time.Time `json:"archived_at"`
}

type View struct {
	AgentGroups           []string               `json:"agent_groups"`
	ShortID               string                 `json:"short_id"`
	ID                    string                 `json:"id"`
	Name                  string                 `json:"name"`
	ProviderType          string                 `json:"provider_type"`
	ProviderSchemaVersion int                    `json:"provider_schema_version"`
	Enabled               bool                   `json:"enabled"`
	Config                map[string]any         `json:"config"`
	ConfigVersion         int                    `json:"config_version"`
	RatePerSecond         float64                `json:"rate_per_second"`
	Burst                 int                    `json:"burst"`
	MaxConcurrency        int                    `json:"max_concurrency"`
	TimeoutMS             int                    `json:"timeout_ms"`
	MaxAttempts           int                    `json:"max_attempts"`
	Health                Health                 `json:"health"`
	Secrets               map[string]SecretState `json:"secrets"`
	CreatedAt             time.Time              `json:"created_at"`
	UpdatedAt             time.Time              `json:"updated_at"`
	ArchivedAt            *time.Time             `json:"archived_at"`
}

type Actor struct{ ID, RequestID, IPAddress string }

type Audit struct {
	ID, ActorID, Action, ResourceID, RequestID, IPAddress string
	Summary                                               map[string]any
	CreatedAt                                             time.Time
}

type TestEntry struct {
	MessageID, DeliveryID, ChannelID, ChannelName, ProviderType string
	ConfigVersion, MaxAttempts                                  int
	RequestID, PayloadJSON, PayloadHash                         string
	CreatedAt                                                   time.Time
}

type QueueSummary struct {
	PendingRetryCount int `json:"pending_retry_count"`
	ProcessingCount   int `json:"processing_count"`
	TestPendingCount  int `json:"test_pending_count"`
}

type DisableResult struct {
	Updated         bool   `json:"updated"`
	PendingPolicy   string `json:"pending_policy"`
	CancelledCount  int    `json:"cancelled_count"`
	RetainedCount   int    `json:"retained_count"`
	ProcessingCount int    `json:"processing_count"`
}

type Store interface {
	List(context.Context) ([]Channel, error)
	ListSummaries(context.Context) ([]Summary, error)
	Get(context.Context, string) (Channel, error)
	Create(context.Context, Channel, Audit) error
	Update(context.Context, Channel, bool, bool, Audit) error
	SetEnabled(context.Context, string, bool, time.Time, Audit) error
	QueueSummary(context.Context, string) (QueueSummary, error)
	Disable(context.Context, string, string, bool, time.Time, Audit) (DisableResult, error)
	Archive(context.Context, string, time.Time, Audit) error
	CreateTest(context.Context, TestEntry, Audit) error
}

type Service struct {
	store          Store
	providers      *providers.Registry
	secrets        *secrets.Manager
	clock          clock.Clock
	ids            ids.Generator
	onChange       func(context.Context) error
	onTestEnqueued func(string)
	onStateChange  func(id, state string)
}

func (s *Service) SetOnChange(callback func(context.Context) error) { s.onChange = callback }
func (s *Service) SetOnTestEnqueued(callback func(string))          { s.onTestEnqueued = callback }
func (s *Service) SetOnStateChange(callback func(id, state string)) { s.onStateChange = callback }

func (s *Service) stateChanged(ctx context.Context, id, state string) error {
	// 数据已提交，先同步在线连接，即使后续路由重载失败也必须让旧会话失效。
	if s.onStateChange != nil {
		s.onStateChange(id, state)
	}
	return s.changed(ctx)
}

func (s *Service) changed(ctx context.Context) error {
	if s.onChange != nil {
		return s.onChange(ctx)
	}
	return nil
}

type CreateInput struct {
	AgentGroups                                   []string
	ShortID                                       string
	Name, ProviderType                            string
	Config                                        map[string]any
	RatePerSecond                                 *float64
	Burst, MaxConcurrency, TimeoutMS, MaxAttempts *int
}

type UpdateInput struct {
	AgentGroups     []string
	ShortID         *string
	Name            *string
	ProviderType    *string
	Config          map[string]any
	ClearSecretKeys []string
	RatePerSecond   *float64
	Burst           *int
	MaxConcurrency  *int
	TimeoutMS       *int
	MaxAttempts     *int
}

func NewService(store Store, registry *providers.Registry, manager *secrets.Manager, timeSource clock.Clock, generator ids.Generator) *Service {
	return &Service{store: store, providers: registry, secrets: manager, clock: timeSource, ids: generator}
}

func (s *Service) ListSummaries(ctx context.Context) ([]Summary, error) {
	return s.store.ListSummaries(ctx)
}

func (s *Service) List(ctx context.Context) ([]View, error) {
	items, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	views := make([]View, 0, len(items))
	for _, item := range items {
		view, err := s.view(item)
		if err != nil {
			return nil, err
		}
		views = append(views, view)
	}
	return views, nil
}

func (s *Service) Get(ctx context.Context, id string) (View, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	return s.view(item)
}

func (s *Service) Create(ctx context.Context, input CreateInput, actor Actor) (View, error) {
	provider, err := s.providers.Provider(input.ProviderType)
	if err != nil {
		return View{}, validation("provider_type")
	}
	name := strings.TrimSpace(input.Name)
	if name == "" || len(name) > 128 {
		return View{}, validation("name")
	}
	if input.ShortID != "" && !shortIDPattern.MatchString(input.ShortID) {
		return View{}, ErrShortIDInvalid
	}
	definition := provider.Definition()
	config := withDefaults(definition.Form, input.Config)
	public, secretValues, err := providers.SplitConfig(definition.Form, config)
	if err != nil {
		return View{}, err
	}
	decoded, err := provider.DecodeConfig(mustJSON(public), secretValues)
	if err != nil {
		return View{}, err
	}
	if err := provider.ValidateConfig(ctx, decoded); err != nil {
		return View{}, err
	}
	if err := validateDelivery(input.RatePerSecond, input.Burst, input.MaxConcurrency, input.TimeoutMS, input.MaxAttempts); err != nil {
		return View{}, err
	}
	now := s.clock.Now()
	id, err := s.ids.New()
	if err != nil {
		return View{}, err
	}
	if input.AgentGroups == nil {
		input.AgentGroups = []string{"default"}
	}
	item := Channel{AgentGroups: input.AgentGroups, ID: id, ShortID: input.ShortID, Name: name, ProviderType: definition.Type, ProviderSchemaVersion: definition.SchemaVersion, ConfigVersion: 1, Config: public, RatePerSecond: valueOr(input.RatePerSecond, definition.DefaultRateLimit.RatePerSecond), Burst: valueOr(input.Burst, definition.DefaultRateLimit.Burst), MaxConcurrency: valueOr(input.MaxConcurrency, definition.DefaultRateLimit.MaxConcurrency), TimeoutMS: valueOr(input.TimeoutMS, definition.DefaultTimeoutMS), MaxAttempts: valueOr(input.MaxAttempts, definition.DefaultMaxAttempts), Health: Health{Status: "unknown"}, CreatedAt: now, UpdatedAt: now}
	if len(secretValues) > 0 {
		item.Secret, err = s.encrypt(id, definition.Type, secretValues, now)
		if err != nil {
			return View{}, err
		}
	}
	fields := []string{"name", "provider_type", "config", "secret_keys", "delivery_settings"}
	if item.ShortID != "" {
		fields = append(fields, "short_id")
	}
	audit, err := s.audit(actor, "channel.create", id, fields, now)
	if err != nil {
		return View{}, err
	}
	if err := s.store.Create(ctx, item, audit); err != nil {
		return View{}, err
	}
	if err := s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.view(item)
}

func (s *Service) Update(ctx context.Context, id string, input UpdateInput, actor Actor) (View, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	if item.ArchivedAt != nil {
		return View{}, ErrArchived
	}
	if input.ProviderType != nil && *input.ProviderType != item.ProviderType {
		return View{}, ErrProviderImmutable
	}
	provider, err := s.providers.Provider(item.ProviderType)
	if err != nil {
		return View{}, err
	}
	definition := provider.Definition()
	secretValues, err := s.decrypt(item)
	if err != nil {
		return View{}, err
	}
	changed := []string{}
	groupsChanged := input.AgentGroups != nil && !equalJSON(input.AgentGroups, item.AgentGroups)
	if groupsChanged {
		item.AgentGroups = input.AgentGroups
		changed = append(changed, "agent_groups")
	}
	configChanged := false
	shortIDChanged := input.ShortID != nil && *input.ShortID != item.ShortID
	if shortIDChanged {
		if *input.ShortID != "" && !shortIDPattern.MatchString(*input.ShortID) {
			return View{}, ErrShortIDInvalid
		}
		item.ShortID = *input.ShortID
		changed = append(changed, "short_id")
	}
	if input.Name != nil {
		name := strings.TrimSpace(*input.Name)
		if name == "" || len(name) > 128 {
			return View{}, validation("name")
		}
		if name != item.Name {
			item.Name = name
			changed = append(changed, "name")
		}
	}
	if input.Config != nil {
		candidate := withDefaults(definition.Form, input.Config)
		public, replacements, splitErr := splitUpdateConfig(definition.Form, candidate)
		if splitErr != nil {
			return View{}, splitErr
		}
		for key, value := range replacements {
			if value != "" && secretValues[key] != value {
				secretValues[key] = value
				configChanged = true
			}
		}
		if !equalJSON(public, item.Config) {
			item.Config = public
			configChanged = true
		}
	}
	secretKeys := secretFieldKeys(definition.Form)
	for _, key := range input.ClearSecretKeys {
		if !secretKeys[key] {
			return View{}, validation("clear_secret_keys")
		}
		if _, exists := secretValues[key]; exists {
			delete(secretValues, key)
			configChanged = true
		}
	}
	combined, err := provider.DecodeConfig(mustJSON(item.Config), secretValues)
	if err != nil {
		return View{}, err
	}
	if err := provider.ValidateConfig(ctx, combined); err != nil {
		return View{}, err
	}
	if err := applyDelivery(&item, input, &changed); err != nil {
		return View{}, err
	}
	now := s.clock.Now()
	if configChanged {
		item.ConfigVersion++
		item.Health.Status, item.Health.ConsecutiveFailures = "unknown", 0
		item.Health.BlockedUntil = nil
		changed = append(changed, "config")
		if len(secretValues) == 0 {
			item.Secret = nil
		} else {
			item.Secret, err = s.encrypt(item.ID, item.ProviderType, secretValues, now)
			if err != nil {
				return View{}, err
			}
		}
	}
	item.UpdatedAt = now
	changed = uniqueSorted(changed)
	audit, err := s.audit(actor, "channel.update", id, changed, now)
	if err != nil {
		return View{}, err
	}
	if err := s.store.Update(ctx, item, configChanged, shortIDChanged, audit); err != nil {
		return View{}, err
	}
	if groupsChanged && item.ProviderType == "notifyrelay" && s.onStateChange != nil {
		s.onStateChange(id, "disconnect")
	}
	if err := s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.view(item)
}

func (s *Service) Enable(ctx context.Context, id string, actor Actor) error {
	now := s.clock.Now()
	audit, err := s.audit(actor, "channel.enable", id, []string{"enabled"}, now)
	if err != nil {
		return err
	}
	if err := s.store.SetEnabled(ctx, id, true, now, audit); err != nil {
		return err
	}
	return s.stateChanged(ctx, id, "enabled")
}
func (s *Service) QueueSummary(ctx context.Context, id string) (QueueSummary, error) {
	return s.store.QueueSummary(ctx, id)
}
func (s *Service) Disable(ctx context.Context, id, pendingPolicy string, actor Actor) (DisableResult, error) {
	return s.disable(ctx, id, pendingPolicy, false, actor)
}

func (s *Service) RevokeDevice(ctx context.Context, id string, actor Actor) error {
	_, err := s.disable(ctx, id, "cancel", true, actor)
	return err
}

func (s *Service) disable(ctx context.Context, id, pendingPolicy string, revoke bool, actor Actor) (DisableResult, error) {
	if pendingPolicy == "" {
		pendingPolicy = "cancel"
	}
	if pendingPolicy != "cancel" && pendingPolicy != "retain" {
		return DisableResult{}, ErrInvalid
	}
	now := s.clock.Now()
	action, state := "channel.disable", "disabled"
	if revoke {
		action, state = "push.revoke", "revoke"
	}
	audit, err := s.audit(actor, action, id, []string{"enabled", "pending_policy"}, now)
	if err != nil {
		return DisableResult{}, err
	}
	result, err := s.store.Disable(ctx, id, pendingPolicy, revoke, now, audit)
	if err != nil {
		return DisableResult{}, err
	}
	if err := s.stateChanged(ctx, id, state); err != nil {
		return DisableResult{}, err
	}
	return result, nil
}

func (s *Service) Archive(ctx context.Context, id string, actor Actor) error {
	now := s.clock.Now()
	audit, err := s.audit(actor, "channel.archive", id, []string{"archived_at", "enabled", "routing_rule_targets.enabled"}, now)
	if err != nil {
		return err
	}
	if err := s.store.Archive(ctx, id, now, audit); err != nil {
		return err
	}
	return s.stateChanged(ctx, id, "revoke")
}

func (s *Service) Clone(ctx context.Context, id string, actor Actor) (View, error) {
	source, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	if source.ArchivedAt != nil {
		return View{}, ErrArchived
	}
	values, err := s.decrypt(source)
	if err != nil {
		return View{}, err
	}
	now := s.clock.Now()
	newID, err := s.ids.New()
	if err != nil {
		return View{}, err
	}
	item := source
	item.ShortID = ""
	item.ID, item.Name, item.Enabled = newID, source.Name+" copy", false
	item.ConfigVersion, item.Health, item.CreatedAt, item.UpdatedAt, item.ArchivedAt = 1, Health{Status: "unknown"}, now, now, nil
	if len(values) > 0 {
		item.Secret, err = s.encrypt(newID, item.ProviderType, values, now)
		if err != nil {
			return View{}, err
		}
	} else {
		item.Secret = nil
	}
	audit, err := s.audit(actor, "channel.clone", newID, []string{"source_channel_id", "name", "config", "secret_keys"}, now)
	if err != nil {
		return View{}, err
	}
	audit.Summary["source_channel_id"] = source.ID
	if err := s.store.Create(ctx, item, audit); err != nil {
		return View{}, err
	}
	if err := s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.view(item)
}

func (s *Service) Test(ctx context.Context, id string, actor Actor) (string, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if item.ArchivedAt != nil {
		return "", ErrArchived
	}
	messageID, err := s.ids.New()
	if err != nil {
		return "", err
	}
	deliveryID, err := s.ids.New()
	if err != nil {
		return "", err
	}
	now := s.clock.Now()
	payload := `{"stage":5,"title":"NotifyRelay test","content":"Channel test delivery"}`
	if item.ProviderType != "fake" {
		provider, providerErr := s.providers.Provider(item.ProviderType)
		if providerErr != nil {
			return "", providerErr
		}
		// 通道默认使用独立标题和纯文本正文，只有协议要求特定格式的通道才需要定制测试内容。
		format, body := "text", "Channel test delivery"
		if item.ProviderType == "generic_webhook" {
			format, body = "json", payload
		} else if item.ProviderType == "smtp" {
			if sendHTML, _ := item.Config["send_html"].(bool); sendHTML {
				format, body = "html", "<p>Channel test delivery</p>"
			}
		} else if item.ProviderType == "telegram" {
			format, body = "text", "NotifyRelay test\nChannel test delivery"
			switch item.Config["parse_mode"] {
			case "HTML":
				format, body = "html", "<b>NotifyRelay test</b>\nChannel test delivery"
			case "MarkdownV2":
				format, body = "markdown_v2", "*NotifyRelay test*\nChannel test delivery"
			}
		} else if messageType, ok := item.Config["message_type"].(string); ok {
			format = messageType
			body = "NotifyRelay test\nChannel test delivery"
			if item.ProviderType == "dingtalk_robot" && format == "markdown" {
				body = "## NotifyRelay test\n\nChannel test delivery"
			} else if item.ProviderType == "feishu_robot" && format == "post" {
				body = `{"title":"NotifyRelay test","content":[[{"tag":"text","text":"Channel test delivery"}]]}`
			} else if item.ProviderType == "feishu_robot" && format == "interactive" {
				format, body = "card", `{"header":{"title":{"tag":"plain_text","content":"NotifyRelay test"}},"elements":[{"tag":"div","text":{"tag":"plain_text","content":"Channel test delivery"}}]}`
			}
		}
		rendered, renderErr := provider.Render(ctx, providers.RenderInput{Config: item.Config}, providers.CompiledTemplate{Value: providers.TemplateOutput{Format: format, Subject: "NotifyRelay test", Title: "NotifyRelay test", Body: body}})
		if renderErr != nil {
			return "", renderErr
		}
		raw, marshalErr := json.Marshal(rendered.Value)
		if marshalErr != nil {
			return "", marshalErr
		}
		payload = string(raw)
	}
	hash := sha256.Sum256([]byte(payload))
	entry := TestEntry{MessageID: messageID, DeliveryID: deliveryID, ChannelID: item.ID, ChannelName: item.Name, ProviderType: item.ProviderType, ConfigVersion: item.ConfigVersion, MaxAttempts: item.MaxAttempts, RequestID: actor.RequestID, PayloadJSON: payload, PayloadHash: hex.EncodeToString(hash[:]), CreatedAt: now}
	audit, err := s.audit(actor, "channel.test.enqueue", id, []string{"message_id", "delivery_id", "kind", "status"}, now)
	if err != nil {
		return "", err
	}
	audit.Summary["delivery_id"] = deliveryID
	if err := s.store.CreateTest(ctx, entry, audit); err != nil {
		return "", err
	}
	if s.onTestEnqueued != nil {
		s.onTestEnqueued(item.ID)
	}
	return deliveryID, nil
}

func (s *Service) Health(ctx context.Context, id string) (Health, error) {
	item, err := s.store.Get(ctx, id)
	return item.Health, err
}

func (s *Service) view(item Channel) (View, error) {
	provider, err := s.providers.Provider(item.ProviderType)
	if err != nil {
		return View{}, err
	}
	values, err := s.decrypt(item)
	if err != nil {
		return View{}, err
	}
	states := map[string]SecretState{}
	for key := range secretFieldKeys(provider.Definition().Form) {
		_, set := values[key]
		masked := ""
		if set {
			masked = "********"
		}
		states[key] = SecretState{IsSet: set, Masked: masked}
	}
	return View{AgentGroups: item.AgentGroups, ID: item.ID, ShortID: item.ShortID, Name: item.Name, ProviderType: item.ProviderType, ProviderSchemaVersion: item.ProviderSchemaVersion, Enabled: item.Enabled, Config: item.Config, ConfigVersion: item.ConfigVersion, RatePerSecond: item.RatePerSecond, Burst: item.Burst, MaxConcurrency: item.MaxConcurrency, TimeoutMS: item.TimeoutMS, MaxAttempts: item.MaxAttempts, Health: item.Health, Secrets: states, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, ArchivedAt: item.ArchivedAt}, nil
}

func (s *Service) decrypt(item Channel) (map[string]string, error) {
	if item.Secret == nil {
		return map[string]string{}, nil
	}
	return s.secrets.Decrypt(secrets.Ciphertext{Version: item.Secret.Version, Nonce: item.Secret.Nonce, Ciphertext: item.Secret.Ciphertext}, secrets.ChannelAAD(item.ID, item.ProviderType))
}
func (s *Service) encrypt(id, providerType string, values map[string]string, now time.Time) (*EncryptedSecrets, error) {
	value, err := s.secrets.Encrypt(values, secrets.ChannelAAD(id, providerType))
	if err != nil {
		return nil, err
	}
	return &EncryptedSecrets{Version: value.Version, Nonce: value.Nonce, Ciphertext: value.Ciphertext, UpdatedAt: now}, nil
}
func (s *Service) audit(actor Actor, action, resourceID string, fields []string, now time.Time) (Audit, error) {
	id, err := s.ids.New()
	if err != nil {
		return Audit{}, err
	}
	return Audit{ID: id, ActorID: actor.ID, Action: action, ResourceID: resourceID, RequestID: actor.RequestID, IPAddress: actor.IPAddress, Summary: map[string]any{"fields": uniqueSorted(fields)}, CreatedAt: now}, nil
}

func splitUpdateConfig(schema providers.FormSchema, config map[string]any) (map[string]any, map[string]string, error) {
	secretFields := secretFieldKeys(schema)
	validationInput := map[string]any{}
	for key, value := range config {
		if secretFields[key] && value == "" {
			continue
		}
		validationInput[key] = value
	}
	public := map[string]any{}
	replacements := map[string]string{}
	for key, value := range validationInput {
		if !secretFields[key] {
			public[key] = value
			continue
		}
		encoded, err := json.Marshal(value)
		if err != nil {
			return nil, nil, err
		}
		if text, ok := value.(string); ok {
			replacements[key] = text
		} else {
			replacements[key] = string(encoded)
		}
	}
	for key := range config {
		if !fieldExists(schema, key) {
			return nil, nil, providers.ValidationErrors{key: {Reason: "UNKNOWN_FIELD", Message: "Unknown field"}}
		}
	}
	return public, replacements, nil
}
func withDefaults(schema providers.FormSchema, input map[string]any) map[string]any {
	result := map[string]any{}
	for key, value := range input {
		result[key] = value
	}
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			if _, ok := result[field.Key]; !ok && field.Default != nil {
				result[field.Key] = field.Default
			}
		}
	}
	return result
}
func secretFieldKeys(schema providers.FormSchema) map[string]bool {
	result := map[string]bool{}
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			if field.Secret {
				result[field.Key] = true
			}
		}
	}
	return result
}
func fieldExists(schema providers.FormSchema, key string) bool {
	for _, section := range schema.Sections {
		for _, field := range section.Fields {
			if field.Key == key {
				return true
			}
		}
	}
	return false
}
func validateDelivery(rate *float64, burst, concurrency, timeout, attempts *int) error {
	if rate != nil && *rate <= 0 {
		return validation("rate_per_second")
	}
	if burst != nil && *burst < 1 {
		return validation("burst")
	}
	if concurrency != nil && (*concurrency < 1 || *concurrency > 64) {
		return validation("max_concurrency")
	}
	if timeout != nil && (*timeout < 1000 || *timeout > 120000) {
		return validation("timeout_ms")
	}
	if attempts != nil && (*attempts < 1 || *attempts > 32) {
		return validation("max_attempts")
	}
	return nil
}
func applyDelivery(item *Channel, input UpdateInput, changed *[]string) error {
	if err := validateDelivery(input.RatePerSecond, input.Burst, input.MaxConcurrency, input.TimeoutMS, input.MaxAttempts); err != nil {
		return err
	}
	if input.RatePerSecond != nil && *input.RatePerSecond != item.RatePerSecond {
		item.RatePerSecond = *input.RatePerSecond
		*changed = append(*changed, "rate_per_second")
	}
	if input.Burst != nil && *input.Burst != item.Burst {
		item.Burst = *input.Burst
		*changed = append(*changed, "burst")
	}
	if input.MaxConcurrency != nil && *input.MaxConcurrency != item.MaxConcurrency {
		item.MaxConcurrency = *input.MaxConcurrency
		*changed = append(*changed, "max_concurrency")
	}
	if input.TimeoutMS != nil && *input.TimeoutMS != item.TimeoutMS {
		item.TimeoutMS = *input.TimeoutMS
		*changed = append(*changed, "timeout_ms")
	}
	if input.MaxAttempts != nil && *input.MaxAttempts != item.MaxAttempts {
		item.MaxAttempts = *input.MaxAttempts
		*changed = append(*changed, "max_attempts")
	}
	return nil
}
func valueOr[T any](value *T, fallback T) T {
	if value != nil {
		return *value
	}
	return fallback
}
func mustJSON(value any) []byte      { encoded, _ := json.Marshal(value); return encoded }
func equalJSON(left, right any) bool { return bytes.Equal(mustJSON(left), mustJSON(right)) }
func validation(field string) error  { return fmt.Errorf("%w: %s", ErrInvalid, field) }
func uniqueSorted(values []string) []string {
	seen := map[string]bool{}
	for _, value := range values {
		seen[value] = true
	}
	result := make([]string, 0, len(seen))
	for value := range seen {
		result = append(result, value)
	}
	sort.Strings(result)
	return result
}
