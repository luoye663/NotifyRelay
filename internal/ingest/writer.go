package ingest

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/faultinject"
	"github.com/luoye663/NotifyRelay/internal/ids"
	"github.com/luoye663/NotifyRelay/internal/observability"
	"github.com/luoye663/NotifyRelay/internal/operations"
	"github.com/luoye663/NotifyRelay/internal/providers"
	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

type Store interface {
	DirectShortIDs(context.Context, []string) (map[string]string, error)
	DirectTargets(context.Context, []string) ([]routing.Target, error)
	Persist(context.Context, []PreparedCommand) []Result
	Status(context.Context, string, string) (MessageStatus, error)
	Protected(context.Context, bool) error
}

type Writer struct {
	budget      *operations.IngestBudget
	store       Store
	routes      *routing.Registry
	templates   *templates.Engine
	providers   *providers.Registry
	clock       clock.Clock
	ids         ids.Generator
	queue       chan Command
	mu          sync.Mutex
	accepting   bool
	done        chan struct{}
	metrics     *observability.Metrics
	onCommitted func([]string, bool)
	configMu    sync.RWMutex
	configs     map[string]map[string]any
}

func (w *Writer) SetMetrics(metrics *observability.Metrics)    { w.metrics = metrics }
func (w *Writer) SetOnCommitted(callback func([]string, bool)) { w.onCommitted = callback }

func NewWriter(store Store, routes *routing.Registry, engine *templates.Engine, providersRegistry *providers.Registry, timeSource clock.Clock, generator ids.Generator, capacity int, budgets ...*operations.IngestBudget) *Writer {
	if capacity <= 0 || capacity > QueueCapacity {
		capacity = QueueCapacity
	}
	writer := &Writer{store: store, routes: routes, templates: engine, providers: providersRegistry, clock: timeSource, ids: generator, queue: make(chan Command, capacity), accepting: true, done: make(chan struct{})}
	if len(budgets) > 0 {
		writer.budget = budgets[0]
	} else {
		writer.budget = operations.NewIngestBudget(0, 0)
	}
	go writer.run()
	return writer
}
func (w *Writer) Submit(command Command) error {
	if command.Memory == nil {
		command.Memory = w.Reserve()
	}
	if err := command.Memory.reserveInputs(command.Inputs); err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if !w.accepting {
		command.Memory.Release()
		return ErrClosed
	}
	command.queuedAt = time.Now()
	select {
	case w.queue <- command:
		if w.metrics != nil {
			w.metrics.IngestDepth.Set(float64(len(w.queue)))
		}
		return nil
	default:
		command.Memory.Release()
		return ErrOverloaded
	}
}
func (w *Writer) Close(ctx context.Context) error {
	w.mu.Lock()
	if w.accepting {
		w.accepting = false
		close(w.queue)
	}
	w.mu.Unlock()
	select {
	case <-w.done:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
func (w *Writer) Status(ctx context.Context, tokenID, messageID string) (MessageStatus, error) {
	return w.store.Status(ctx, tokenID, messageID)
}

func (w *Writer) Ready() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.accepting
}

func (w *Writer) Depth() int { return len(w.queue) }

func (w *Writer) run() {
	defer close(w.done)
	for {
		first, ok := <-w.queue
		if !ok {
			return
		}
		commands := []Command{first}
		messageCount := len(first.Inputs)
		if len(first.Inputs) > MaxInternalMessages {
			w.process(commands)
			continue
		}
		timer := time.NewTimer(BatchWait)
	collect:
		for len(commands) < MaxInternalCommands && messageCount < MaxInternalMessages {
			select {
			case command, ok := <-w.queue:
				if !ok {
					timer.Stop()
					w.process(commands)
					return
				}
				if len(command.Inputs) > MaxInternalMessages {
					w.process(commands)
					w.process([]Command{command})
					timer.Stop()
					commands = nil
					break collect
				}
				if messageCount+len(command.Inputs) > MaxInternalMessages {
					w.process(commands)
					commands = []Command{command}
					messageCount = len(command.Inputs)
					timer.Reset(BatchWait)
					continue
				}
				commands = append(commands, command)
				messageCount += len(command.Inputs)
			case <-timer.C:
				break collect
			}
		}
		if !timer.Stop() {
			select {
			case <-timer.C:
			default:
			}
		}
		if len(commands) > 0 {
			w.process(commands)
		}
	}
}
func (w *Writer) process(commands []Command) {
	prepared := make([]PreparedCommand, len(commands))
	immediate := false
	for index, command := range commands {
		prepared[index] = w.prepare(command)
		for _, message := range prepared[index].Messages {
			immediate = immediate || len(message.Deliveries) > 0
		}
	}
	if err := w.store.Protected(context.Background(), immediate); err != nil {
		for index := range prepared {
			if prepared[index].Err == nil {
				prepared[index].Err = err
			}
		}
	}
	started := time.Now()
	results := w.store.Persist(context.Background(), prepared)
	if w.metrics != nil {
		elapsed := time.Since(started).Seconds()
		w.metrics.IngestStage.WithLabelValues("persist").Observe(elapsed)
		w.metrics.DatabaseWrite.Observe(elapsed)
	}
	faultinject.Point("ingest")
	channels := map[string]struct{}{}
	digestChanged := false
	for index, result := range results {
		if result.Err != nil {
			continue
		}
		committed := false
		for _, message := range result.Messages {
			committed = committed || !message.Deduplicated
		}
		if !committed {
			continue
		}
		for _, message := range prepared[index].Messages {
			for _, delivery := range message.Deliveries {
				channels[delivery.Target.ChannelID] = struct{}{}
			}
			digestChanged = digestChanged || len(message.Digests) > 0
		}
	}
	if w.onCommitted != nil && (len(channels) > 0 || digestChanged) {
		ids := make([]string, 0, len(channels))
		for id := range channels {
			ids = append(ids, id)
		}
		w.onCommitted(ids, digestChanged)
	}
	if w.metrics != nil {
		for index, result := range results {
			if result.Err != nil && (strings.Contains(result.Err.Error(), "SQLITE_BUSY") || strings.Contains(result.Err.Error(), "database is locked")) {
				w.metrics.SQLiteBusy.Inc()
			}
			if result.Err == nil {
				w.metrics.IngestMessages.Add(float64(len(commands[index].Inputs)))
				w.metrics.IngestBatch.Observe(float64(len(commands[index].Inputs)))
			}
		}
		w.metrics.IngestDepth.Set(float64(len(w.queue)))
	}
	for index, command := range commands {
		command.Memory.Release()
		command.ResultCh <- results[index]
	}
}

func (w *Writer) prepare(command Command) PreparedCommand {
	var routeTime, renderTime time.Duration
	if w.metrics != nil {
		w.metrics.IngestStage.WithLabelValues("queue").Observe(time.Since(command.queuedAt).Seconds())
		defer func() {
			w.metrics.IngestStage.WithLabelValues("route").Observe(routeTime.Seconds())
			w.metrics.IngestStage.WithLabelValues("render").Observe(renderTime.Seconds())
		}()
	}
	result := PreparedCommand{Auth: command.Auth, CallerIP: command.CallerIP}
	if !command.Atomic || len(command.Inputs) == 0 || len(command.Inputs) > MaxBatchMessages {
		result.Err = validation("atomic or messages")
		return result
	}
	result.Messages = make([]PreparedMessage, 0, len(command.Inputs))
	now := w.clock.Now()
	resolveChannel := w.directResolver(command.Auth)
	for index, input := range command.Inputs {
		if index == 0 && command.HeaderIdempotencyKey != "" {
			input.IdempotencyKey = command.HeaderIdempotencyKey
		}
		normalized, err := normalizeRequest(input, command.Options, now, resolveChannel)
		if err != nil {
			result.Err = err
			return result
		}
		messageID, err := w.ids.New()
		if err != nil {
			result.Err = err
			return result
		}
		message := PreparedMessage{ID: messageID, RequestID: command.RequestID, Input: normalized}
		routeMessage := routing.Message{Title: normalized.Title, Content: normalized.Content, ContentFormat: normalized.ContentFormat, Level: normalized.Level, Source: normalized.Source, RouteKey: normalized.RouteKey, URL: normalized.URL, Tags: normalized.Tags, Metadata: normalized.Metadata}
		start := time.Now()
		targets := []routing.Target{}
		if len(normalized.ChannelIDs) > 0 {
			if normalized.AlsoApplyRoutes && !command.Auth.HasScope("messages:send:routes-and-direct") {
				result.Err = ErrRoutesAndDirectScope
				return result
			}
			direct, err := w.store.DirectTargets(context.Background(), normalized.ChannelIDs)
			if err != nil {
				result.Err = err
				return result
			}
			if len(direct) != len(normalized.ChannelIDs) {
				result.Err = ErrPermission
				return result
			}
			targets = append(targets, direct...)
			for _, target := range direct {
				if target.Channel.Archived {
					result.Err = ErrChannelArchived
					return result
				}
				if !target.Channel.Enabled {
					result.Err = ErrChannelDisabled
					return result
				}
				if target.TemplateID == "" {
					result.Err = ErrDirectTemplate
					return result
				}
			}
			if normalized.AlsoApplyRoutes {
				match := w.routes.Match(routeMessage)
				message.MatchedRules = match.MatchedIDs
				targets = append(targets, match.Targets...)
			}
		} else {
			match := w.routes.Match(routeMessage)
			message.MatchedRules = match.MatchedIDs
			targets = match.Targets
		}
		if len(normalized.ChannelIDs) > 0 && normalized.AlsoApplyRoutes {
			targets = deduplicateTargets(targets)
		}
		routeTime += time.Since(start)
		start = time.Now()
		for _, target := range targets {
			// 每次展开前先预留目标快照、ID 和 SQL 参数，渲染后再按实际编码长度追加。
			if result.Err = command.Memory.grow(1536); result.Err != nil {
				return result
			}
			if target.Channel.Archived || target.Template.Archived || !target.Template.Enabled {
				result.Err = ErrValidation
				return result
			}
			if target.DeliveryMode == "digest" {
				id, err := w.ids.New()
				if err != nil {
					result.Err = err
					return result
				}
				key := target.AggregationKey(routeMessage)
				start := time.UnixMilli(FloorWindow(normalized.Scheduled.UnixMilli(), int64(target.AggregateWindowMS)))
				message.Digests = append(message.Digests, Digest{ID: id, Target: target, AggregationKey: key, WindowStart: start, WindowEnd: start.Add(time.Duration(target.AggregateWindowMS) * time.Millisecond)})
				continue
			}
			delivery, err := w.render(context.Background(), messageID, normalized, target)
			if err != nil {
				result.Err = err
				return result
			}
			if result.Err = command.Memory.grow(int64(len(delivery.PayloadJSON)) * 2); result.Err != nil {
				return result
			}
			message.Deliveries = append(message.Deliveries, delivery)
		}
		renderTime += time.Since(start)
		if len(message.Deliveries) == 0 && len(message.Digests) == 0 {
			if command.Auth.RejectIfNoRoute {
				result.Err = ErrNoRoute
				return result
			}
			message.Status = "no_route"
		} else if len(message.Deliveries) > 0 {
			message.Status = "routed"
		} else {
			message.Status = "aggregated"
		}
		result.Messages = append(result.Messages, message)
	}
	return result
}

// FloorWindow uses mathematical floor rather than Go's truncation toward zero.
func FloorWindow(value, window int64) int64 {
	quotient := value / window
	if value%window < 0 {
		quotient--
	}
	return quotient * window
}
func (w *Writer) render(ctx context.Context, messageID string, input Normalized, target routing.Target) (Delivery, error) {
	message := templates.TemplateMessage{ID: messageID, GroupKey: input.GroupKey, Title: input.Title, Content: input.Content, ContentFormat: input.ContentFormat, Level: input.Level, Source: input.Source, RouteKey: input.RouteKey, URL: input.URL, Tags: input.Tags, Metadata: input.Metadata, CreatedAt: input.Created, ScheduledAt: input.Scheduled}
	output, err := w.templates.Render(target.Template.ID, target.Template.Version, target.Template.Draft, message)
	if err != nil {
		return Delivery{}, fmt.Errorf("%w: %v", ErrTemplateRender, err)
	}
	provider, err := w.providers.Provider(target.Channel.ProviderType)
	if err != nil {
		return Delivery{}, err
	}
	config, err := w.publicConfig(target.Channel.ConfigJSON)
	if err != nil {
		return Delivery{}, err
	}
	payload, err := provider.Render(ctx, providers.RenderInput{Message: message, Config: config}, providers.CompiledTemplate{Value: output})
	if err != nil {
		return Delivery{}, err
	}
	raw, err := json.Marshal(payload.Value)
	if err != nil {
		return Delivery{}, err
	}
	if len(raw) > templates.HardOutputBytes {
		return Delivery{}, errors.New("rendered payload exceeds limit")
	}
	hash := sha256.Sum256(raw)
	id, err := w.ids.New()
	if err != nil {
		return Delivery{}, err
	}
	attempts := target.Channel.MaxAttempts
	if target.MaxAttemptsOverride != nil {
		attempts = *target.MaxAttemptsOverride
	}
	return Delivery{ID: id, Target: target, PayloadJSON: string(raw), PayloadHash: hex.EncodeToString(hash[:]), MaxAttempts: attempts}, nil
}

// 公开配置按原文缓存，配置变更自然失效。Provider 只读访问，不缓存解密凭据。
func (w *Writer) publicConfig(raw string) (map[string]any, error) {
	w.configMu.RLock()
	config, ok := w.configs[raw]
	w.configMu.RUnlock()
	if ok {
		return config, nil
	}
	config = map[string]any{}
	if raw != "" {
		decoder := json.NewDecoder(strings.NewReader(raw))
		decoder.UseNumber()
		if err := decoder.Decode(&config); err != nil {
			return nil, errors.New("channel public configuration is invalid")
		}
	}
	if len(raw) <= 64<<10 {
		w.configMu.Lock()
		if w.configs == nil {
			w.configs = make(map[string]map[string]any)
		}
		if len(w.configs) >= 64 {
			for key := range w.configs {
				delete(w.configs, key)
				break
			}
		}
		w.configs[raw] = config
		w.configMu.Unlock()
	}
	return config, nil
}

func deduplicateTargets(items []routing.Target) []routing.Target {
	type targetKey struct{ channel, template string }
	seen := map[targetKey]bool{}
	result := items[:0]
	for _, item := range items {
		key := targetKey{item.ChannelID, item.TemplateID}
		if !seen[key] {
			seen[key] = true
			result = append(result, item)
		}
	}
	return result
}

// 每批消息共享一份授权快照。只在遇到系统 ID 以外的值时，才读取允许列表对应的短 ID。
func (w *Writer) directResolver(token auth.TokenMetadata) func(string) (string, error) {
	var shortIDs map[string]string
	return func(id string) (string, error) {
		if !token.HasScope("messages:send:direct") {
			return "", ErrDirectScope
		}
		if token.AllowsChannel(id) {
			return id, nil
		}
		if shortIDs == nil {
			var err error
			shortIDs, err = w.store.DirectShortIDs(context.Background(), token.AllowedChannelIDs())
			if err != nil {
				return "", err
			}
		}
		if resolved, ok := shortIDs[id]; ok && token.AllowsChannel(resolved) {
			return resolved, nil
		}
		return "", ErrPermission
	}
}
