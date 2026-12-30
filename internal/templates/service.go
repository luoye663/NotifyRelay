package templates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/providers"
)

var (
	ErrNotFound        = errors.New("template not found")
	ErrArchived        = errors.New("template is archived")
	ErrBuiltin         = errors.New("built-in template must be cloned")
	ErrReferenced      = errors.New("template is referenced")
	ErrNotArchived     = errors.New("template must be archived before deletion")
	ErrInvalid         = errors.New("template input is invalid")
	ErrVersionConflict = errors.New("template version conflict")
	ErrRender          = errors.New("template render failed")
)

type Template struct {
	ID, Name, ProviderType string
	Draft                  Draft
	Version                int
	Enabled, IsBuiltin     bool
	CreatedAt, UpdatedAt   time.Time
	ArchivedAt             *time.Time
}

type View struct {
	ID                     string               `json:"id"`
	Name                   string               `json:"name"`
	ProviderType           string               `json:"provider_type"`
	Format                 string               `json:"format"`
	SubjectTemplate        string               `json:"subject_template"`
	TitleTemplate          string               `json:"title_template"`
	BodyTemplate           string               `json:"body_template"`
	ExtraTemplateFields    map[string]string    `json:"extra_template_fields"`
	VariableDefinitions    []VariableDefinition `json:"variable_definitions"`
	Version                int                  `json:"version"`
	Enabled                bool                 `json:"enabled"`
	IsBuiltin              bool                 `json:"is_builtin"`
	ReferenceCount         int                  `json:"reference_count"`
	DeletionReferenceCount int                  `json:"deletion_reference_count"`
	CanDelete              bool                 `json:"can_delete"`
	CreatedAt              time.Time            `json:"created_at"`
	UpdatedAt              time.Time            `json:"updated_at"`
	ArchivedAt             *time.Time           `json:"archived_at"`
}

type Actor struct{ ID, RequestID, IPAddress string }
type Audit struct {
	ID, ActorID, Action, ResourceID, RequestID, IPAddress string
	Summary                                               map[string]any
	CreatedAt                                             time.Time
}
type Store interface {
	Seed(context.Context, []Template) error
	List(context.Context) ([]Template, error)
	Get(context.Context, string) (Template, error)
	Create(context.Context, Template, Audit) error
	Update(context.Context, Template, Audit) error
	Archive(context.Context, string, time.Time, Audit) error
	Delete(context.Context, string, Audit) error
	ReferenceCounts(context.Context, []string) (map[string]int, error)
	DeletionReferenceCounts(context.Context, []string) (map[string]int, error)
}

type Service struct {
	store     Store
	providers *providers.Registry
	engine    *Engine
	clock     clock.Clock
	ids       ids.Generator
	onChange  func(context.Context) error
}

func (s *Service) SetOnChange(callback func(context.Context) error) { s.onChange = callback }
func (s *Service) changed(ctx context.Context) error {
	if s.onChange != nil {
		return s.onChange(ctx)
	}
	return nil
}

type Input struct {
	Name, ProviderType string
	Draft              Draft
	Enabled            *bool
}
type PreviewResult struct {
	Payload         any    `json:"payload"`
	CharacterLength int    `json:"character_length"`
	ByteLength      int    `json:"byte_length"`
	Truncated       bool   `json:"truncated"`
	Warning         string `json:"warning,omitempty"`
	WarningLimit    int    `json:"warning_limit,omitempty"`
}

func NewService(store Store, registry *providers.Registry, engine *Engine, timeSource clock.Clock, generator ids.Generator) *Service {
	return &Service{store: store, providers: registry, engine: engine, clock: timeSource, ids: generator}
}
func (s *Service) Seed(ctx context.Context) error {
	return s.store.Seed(ctx, DefaultTemplates(s.clock.Now()))
}
func (s *Service) List(ctx context.Context) ([]View, error) {
	items, err := s.store.List(ctx)
	if err != nil {
		return nil, err
	}
	return s.views(ctx, items)
}
func (s *Service) Get(ctx context.Context, id string) (View, error) {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	views, err := s.views(ctx, []Template{item})
	if err != nil {
		return View{}, err
	}
	return views[0], nil
}

func (s *Service) Create(ctx context.Context, input Input, actor Actor) (View, error) {
	item, err := s.prepare(input)
	if err != nil {
		return View{}, err
	}
	id, err := s.ids.New()
	if err != nil {
		return View{}, err
	}
	now := s.clock.Now()
	item.ID = id
	item.Version = 1
	item.CreatedAt = now
	item.UpdatedAt = now
	if err = s.validateDraft(item); err != nil {
		return View{}, err
	}
	audit, err := s.audit(actor, "template.create", id, now)
	if err != nil {
		return View{}, err
	}
	if err = s.store.Create(ctx, item, audit); err != nil {
		return View{}, err
	}
	if err = s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.Get(ctx, id)
}
func (s *Service) Update(ctx context.Context, id string, input Input, actor Actor) (View, error) {
	current, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	if current.ArchivedAt != nil {
		return View{}, ErrArchived
	}
	if current.IsBuiltin {
		return View{}, ErrBuiltin
	}
	candidate, err := s.prepare(input)
	if err != nil {
		return View{}, err
	}
	candidate.ID = id
	candidate.IsBuiltin = false
	candidate.CreatedAt = current.CreatedAt
	candidate.Version = current.Version
	candidate.UpdatedAt = current.UpdatedAt
	if equalTemplate(current, candidate) {
		return s.Get(ctx, id)
	}
	candidate.Version++
	candidate.UpdatedAt = s.clock.Now()
	if err = s.validateDraft(candidate); err != nil {
		return View{}, err
	}
	audit, err := s.audit(actor, "template.update", id, candidate.UpdatedAt)
	if err != nil {
		return View{}, err
	}
	if err = s.store.Update(ctx, candidate, audit); err != nil {
		return View{}, err
	}
	if err = s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.Get(ctx, id)
}
func (s *Service) Clone(ctx context.Context, id string, actor Actor) (View, error) {
	source, err := s.store.Get(ctx, id)
	if err != nil {
		return View{}, err
	}
	newID, err := s.ids.New()
	if err != nil {
		return View{}, err
	}
	now := s.clock.Now()
	source.Name = strings.TrimSpace(templateName(source) + " copy")
	source.ID = newID
	source.Version = 1
	source.IsBuiltin = false
	source.Enabled = true
	source.CreatedAt = now
	source.UpdatedAt = now
	source.ArchivedAt = nil
	audit, err := s.audit(actor, "template.clone", newID, now)
	if err != nil {
		return View{}, err
	}
	audit.Summary["source_id"] = id
	if err = s.store.Create(ctx, source, audit); err != nil {
		return View{}, err
	}
	if err = s.changed(ctx); err != nil {
		return View{}, err
	}
	return s.Get(ctx, newID)
}
func (s *Service) Archive(ctx context.Context, id string, actor Actor) error {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if item.IsBuiltin {
		return ErrBuiltin
	}
	if item.ArchivedAt != nil {
		return ErrArchived
	}
	now := s.clock.Now()
	audit, err := s.audit(actor, "template.archive", id, now)
	if err != nil {
		return err
	}
	if err := s.store.Archive(ctx, id, now, audit); err != nil {
		return err
	}
	return s.changed(ctx)
}
func (s *Service) Delete(ctx context.Context, id string, actor Actor) error {
	item, err := s.store.Get(ctx, id)
	if err != nil {
		return err
	}
	if item.IsBuiltin {
		return ErrBuiltin
	}
	if item.ArchivedAt == nil {
		return ErrNotArchived
	}
	audit, err := s.audit(actor, "template.delete", id, s.clock.Now())
	if err != nil {
		return err
	}
	if err := s.store.Delete(ctx, id, audit); err != nil {
		return err
	}
	return s.changed(ctx)
}
func (s *Service) Preview(ctx context.Context, providerType string, draft Draft, message TemplateMessage) (PreviewResult, error) {
	if err := s.validateProviderDraft(providerType, draft); err != nil {
		return PreviewResult{}, err
	}
	var output providers.TemplateOutput
	var err error
	if providerType == "digest" {
		output, err = s.engine.RenderDigest("preview", 0, draft, DigestContext{Key: message.RouteKey, WindowStart: message.CreatedAt, WindowEnd: message.ScheduledAt, TotalCount: 1, StoredCount: 1, Items: []TemplateMessage{message}})
	} else {
		output, err = s.engine.Render("preview", 0, draft, message)
	}
	if err != nil {
		return PreviewResult{}, renderFailure(err)
	}
	var payload providers.RenderedPayload
	if providerType == "digest" {
		payload = providers.RenderedPayload{Value: output}
	} else {
		provider, findErr := s.providers.Provider(providerType)
		if findErr != nil {
			return PreviewResult{}, ErrInvalid
		}
		payload, err = provider.Render(ctx, providers.RenderInput{Message: message}, providers.CompiledTemplate{Value: output})
		if err != nil {
			return PreviewResult{}, renderFailure(err)
		}
	}
	raw, err := json.Marshal(payload.Value)
	if err != nil {
		return PreviewResult{}, err
	}
	limit := outputLimit(providerType)
	if len(raw) > limit {
		return PreviewResult{}, renderFailure(fmt.Errorf("rendered payload exceeds %d byte provider limit", limit))
	}
	result := PreviewResult{Payload: payload.Value, CharacterLength: utf8.RuneCount(raw), ByteLength: len(raw)}
	if len(raw) > limit*8/10 {
		result.WarningLimit = limit
		result.Warning = fmt.Sprintf("payload uses more than 80%% of the %d byte provider limit", limit)
	}
	return result, nil
}
func (s *Service) Analyze(draft Draft) ([]string, error) {
	names, err := s.engine.Analyze(draft)
	if err != nil {
		return nil, renderFailure(err)
	}
	return names, nil
}
func (s *Service) prepare(input Input) (Template, error) {
	name := strings.TrimSpace(input.Name)
	if input.Draft.VariableDefinitions == nil {
		input.Draft.VariableDefinitions = []VariableDefinition{}
	}
	if name == "" || len(name) > 128 || input.Draft.BodyTemplate == "" {
		return Template{}, ErrInvalid
	}
	if err := s.validateProviderDraft(input.ProviderType, input.Draft); err != nil {
		return Template{}, err
	}
	if err := s.validateVariableDefinitions(input.ProviderType, input.Draft); err != nil {
		return Template{}, err
	}
	enabled := true
	if input.Enabled != nil {
		enabled = *input.Enabled
	}
	return Template{Name: name, ProviderType: input.ProviderType, Draft: input.Draft, Enabled: enabled}, nil
}

func (s *Service) validateDraft(item Template) error {
	// 待提交的模板可能回滚，走与预览相同的独立编译路径。
	const id, version = "preview", 0
	message := SampleMessage()
	for _, definition := range item.Draft.VariableDefinitions {
		if definition.HasDefault {
			message.Metadata[definition.Name] = definition.Default
		} else {
			message.Metadata[definition.Name] = variableZero(definition.Type)
		}
	}
	if item.ProviderType == "digest" {
		_, err := s.engine.RenderDigest(id, version, item.Draft, DigestContext{Key: message.RouteKey, WindowStart: message.CreatedAt, WindowEnd: message.ScheduledAt, TotalCount: 1, StoredCount: 1, Items: []TemplateMessage{message}})
		if err != nil {
			return renderFailure(err)
		}
		return nil
	}
	_, err := s.engine.Render(id, version, item.Draft, message)
	if err != nil {
		return renderFailure(err)
	}
	return nil
}

var variableNamePattern = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]{0,63}$`)

func (s *Service) validateVariableDefinitions(providerType string, draft Draft) error {
	names, err := s.engine.Analyze(draft)
	if err != nil {
		return renderFailure(err)
	}
	if providerType == "digest" && len(names) > 0 {
		return ErrInvalid
	}
	definitions := make(map[string]VariableDefinition, len(draft.VariableDefinitions))
	for _, definition := range draft.VariableDefinitions {
		if !variableNamePattern.MatchString(definition.Name) || builtinMessageFields[definition.Name] {
			return ErrInvalid
		}
		if _, exists := definitions[definition.Name]; exists || !variableTypeMatches(definition.Type, variableZero(definition.Type)) {
			return ErrInvalid
		}
		if definition.HasDefault && !variableTypeMatches(definition.Type, definition.Default) {
			return ErrInvalid
		}
		definitions[definition.Name] = definition
	}
	if len(names) != len(definitions) {
		return ErrInvalid
	}
	for _, name := range names {
		if _, exists := definitions[name]; !exists {
			return ErrInvalid
		}
	}
	return nil
}

func renderFailure(err error) error { return fmt.Errorf("%w: %v", ErrRender, err) }
func (s *Service) validateProviderDraft(providerType string, draft Draft) error {
	format := draft.Format
	if providerType == "digest" {
		if format != "digest" {
			return ErrInvalid
		}
		return nil
	}
	provider, err := s.providers.Provider(providerType)
	if err != nil {
		return ErrInvalid
	}
	// 预览和保存使用同一套通道专属校验，避免无效点击动作进入正式路由。
	if validator, ok := provider.(interface{ ValidateTemplate(Draft) error }); ok {
		if err := validator.ValidateTemplate(draft); err != nil {
			return renderFailure(err)
		}
	}
	for _, allowed := range provider.Definition().SupportedFormats {
		if format == allowed || format == "markdown_v2" && allowed == "markdown" || providerType == "feishu_robot" && (format == "post" || format == "card") {
			return nil
		}
	}
	return ErrInvalid
}
func (s *Service) views(ctx context.Context, items []Template) ([]View, error) {
	ids := make([]string, len(items))
	for i, item := range items {
		ids[i] = item.ID
	}
	counts, err := s.store.ReferenceCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	deletionCounts, err := s.store.DeletionReferenceCounts(ctx, ids)
	if err != nil {
		return nil, err
	}
	result := make([]View, 0, len(items))
	for _, item := range items {
		result = append(result, view(item, counts[item.ID], deletionCounts[item.ID]))
	}
	return result, nil
}

// 旧数据库的内置模板可能仍保留中文名称。按固定 ID 展示当前名称，保留历史正文和用户副本。
var builtinNames = func() map[string]string {
	names := make(map[string]string)
	for _, item := range DefaultTemplates(time.Time{}) {
		names[item.ID] = item.Name
	}
	return names
}()

func templateName(item Template) string {
	if name, ok := builtinNames[item.ID]; item.IsBuiltin && ok {
		return name
	}
	return item.Name
}

func view(item Template, references, deletionReferences int) View {
	return View{ID: item.ID, Name: templateName(item), ProviderType: item.ProviderType, Format: item.Draft.Format, SubjectTemplate: item.Draft.SubjectTemplate, TitleTemplate: item.Draft.TitleTemplate, BodyTemplate: item.Draft.BodyTemplate, ExtraTemplateFields: item.Draft.ExtraTemplateFields, VariableDefinitions: item.Draft.VariableDefinitions, Version: item.Version, Enabled: item.Enabled, IsBuiltin: item.IsBuiltin, ReferenceCount: references, DeletionReferenceCount: deletionReferences, CanDelete: !item.IsBuiltin && item.ArchivedAt != nil && deletionReferences == 0, CreatedAt: item.CreatedAt, UpdatedAt: item.UpdatedAt, ArchivedAt: item.ArchivedAt}
}
func equalTemplate(a, b Template) bool {
	left, _ := json.Marshal(struct {
		Name, Provider string
		Draft          Draft
		Enabled        bool
	}{a.Name, a.ProviderType, a.Draft, a.Enabled})
	right, _ := json.Marshal(struct {
		Name, Provider string
		Draft          Draft
		Enabled        bool
	}{b.Name, b.ProviderType, b.Draft, b.Enabled})
	return string(left) == string(right)
}
func (s *Service) audit(actor Actor, action, id string, now time.Time) (Audit, error) {
	auditID, err := s.ids.New()
	if err != nil {
		return Audit{}, err
	}
	return Audit{ID: auditID, ActorID: actor.ID, Action: action, ResourceID: id, RequestID: actor.RequestID, IPAddress: actor.IPAddress, Summary: map[string]any{"action": action}, CreatedAt: now}, nil
}
func outputLimit(provider string) int {
	switch provider {
	case "telegram", "wecom_robot":
		return 4096
	case "dingtalk_robot":
		return 20000
	case "feishu_robot":
		return 30000
	case "generic_webhook":
		return 256 << 10
	case "smtp", "notifyrelay", "slack_webhook", "pushplus", "wxpusher", "serverchan", "pushdeer", "gotify":
		// 这些通道在 Render 中按平台的字符数或原文字节数校验。中文或 JSON 转义后的预览可能超过 64 KiB。
		return HardOutputBytes
	default:
		return 64 << 10
	}
}
func SampleMessage() TemplateMessage {
	return TemplateMessage{ID: "preview-message", Title: "Database latency high", Content: "p95 latency exceeded 800ms", ContentFormat: "text", Level: "warning", Source: "monitoring", RouteKey: "ops", URL: "https://example.invalid/incidents/42", Tags: []string{"env:prod", "service:api"}, Metadata: map[string]any{"server": map[string]any{"name": "api-01"}}, CreatedAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC), ScheduledAt: time.Date(2026, 8, 1, 0, 0, 0, 0, time.UTC)}
}
