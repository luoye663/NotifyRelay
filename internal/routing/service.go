package routing

import (
	"context"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/clock"
	"github.com/luoye663/NotifyRelay/internal/ids"
)

type Actor struct{ ID, RequestID, IPAddress string }
type Audit struct {
	ID, ActorID, Action, ResourceID, RequestID, IPAddress string
	Summary                                               map[string]any
	CreatedAt                                             time.Time
}
type Store interface {
	Loader
	LoadSet(context.Context) (Set, error)
	RouteSet(context.Context, Set, *Audit, PrepareSet) (SetResult, error)
	List(context.Context) ([]Rule, error)
	Get(context.Context, string) (Rule, error)
	Create(context.Context, Rule, Audit) error
	Update(context.Context, Rule, Audit) error
	Delete(context.Context, string, Audit) error
	Reorder(context.Context, []string, time.Time, Audit) error
}
type Service struct {
	store    Store
	registry *Registry
	clock    clock.Clock
	ids      ids.Generator
}

func NewService(store Store, registry *Registry, timeSource clock.Clock, generator ids.Generator) *Service {
	return &Service{store: store, registry: registry, clock: timeSource, ids: generator}
}
func (s *Service) List(ctx context.Context) ([]Rule, error)         { return s.store.List(ctx) }
func (s *Service) Get(ctx context.Context, id string) (Rule, error) { return s.store.Get(ctx, id) }
func (s *Service) Create(ctx context.Context, rule Rule, actor Actor) (Rule, error) {
	now := s.clock.Now()
	id, err := s.ids.New()
	if err != nil {
		return Rule{}, err
	}
	rule.ID, rule.Name, rule.CreatedAt, rule.UpdatedAt = id, strings.TrimSpace(rule.Name), now, now
	if err := s.prepareTargets(&rule, now); err != nil {
		return Rule{}, err
	}
	if _, err := Compile(rule); err != nil {
		return Rule{}, err
	}
	audit, err := s.audit(actor, "route.create", id, now)
	if err != nil {
		return Rule{}, err
	}
	if err = s.store.Create(ctx, rule, audit); err != nil {
		return Rule{}, err
	}
	if err = s.registry.Reload(ctx); err != nil {
		return Rule{}, err
	}
	return s.store.Get(ctx, id)
}
func (s *Service) Update(ctx context.Context, id string, rule Rule, actor Actor) (Rule, error) {
	current, err := s.store.Get(ctx, id)
	if err != nil {
		return Rule{}, err
	}
	rule.ID, rule.Name, rule.CreatedAt, rule.UpdatedAt = id, strings.TrimSpace(rule.Name), current.CreatedAt, s.clock.Now()
	resetChangedTargetIDs(current.Targets, rule.Targets)
	if err = s.prepareTargets(&rule, rule.UpdatedAt); err != nil {
		return Rule{}, err
	}
	if _, err = Compile(rule); err != nil {
		return Rule{}, err
	}
	audit, err := s.audit(actor, "route.update", id, rule.UpdatedAt)
	if err != nil {
		return Rule{}, err
	}
	if err = s.store.Update(ctx, rule, audit); err != nil {
		return Rule{}, err
	}
	if err = s.registry.Reload(ctx); err != nil {
		return Rule{}, err
	}
	return s.store.Get(ctx, id)
}
func resetChangedTargetIDs(current, candidates []Target) {
	existing := map[string]Target{}
	for _, target := range current {
		existing[target.ID] = target
	}
	for index := range candidates {
		candidates[index].PreviousID = ""
		before, ok := existing[candidates[index].ID]
		if ok && !sameTargetConfiguration(before, candidates[index]) {
			if before.ChannelID == candidates[index].ChannelID {
				candidates[index].PreviousID = before.ID
			}
			candidates[index].ID = ""
		}
	}
}
func sameTargetConfiguration(left, right Target) bool {
	return left.ChannelID == right.ChannelID && left.TemplateID == right.TemplateID && left.DeliveryMode == right.DeliveryMode && left.DeliveryPriority == right.DeliveryPriority && left.AggregateWindowMS == right.AggregateWindowMS && left.AggregateKeyTemplate == right.AggregateKeyTemplate && left.AggregateMaxItems == right.AggregateMaxItems && left.AggregateOverflow == right.AggregateOverflow && equalOptionalInt(left.MaxAttemptsOverride, right.MaxAttemptsOverride)
}
func equalOptionalInt(left, right *int) bool {
	if left == nil || right == nil {
		return left == nil && right == nil
	}
	return *left == *right
}
func (s *Service) Delete(ctx context.Context, id string, actor Actor) error {
	now := s.clock.Now()
	audit, err := s.audit(actor, "route.delete", id, now)
	if err != nil {
		return err
	}
	if err = s.store.Delete(ctx, id, audit); err != nil {
		return err
	}
	return s.registry.Reload(ctx)
}
func (s *Service) Reorder(ctx context.Context, ids []string, actor Actor) error {
	if len(ids) == 0 || len(ids) > MaxEnabledRules {
		return invalid("order")
	}
	now := s.clock.Now()
	audit, err := s.audit(actor, "route.reorder", "", now)
	if err != nil {
		return err
	}
	if err = s.store.Reorder(ctx, ids, now, audit); err != nil {
		return err
	}
	return s.registry.Reload(ctx)
}
func (s *Service) Test(message Message) MatchResult {
	return MatchRules(s.registry.Snapshot().Rules, message)
}
func (s *Service) Revision() int64 { return s.registry.Snapshot().Revision }
func (s *Service) prepareTargets(rule *Rule, now time.Time) error {
	for index := range rule.Targets {
		target := &rule.Targets[index]
		applyTargetDefaults(target)
		target.RuleID = rule.ID
		target.CreatedAt = now
		target.UpdatedAt = now
		if target.ID == "" {
			id, err := s.ids.New()
			if err != nil {
				return err
			}
			target.ID = id
		}
	}
	return nil
}
func (s *Service) audit(actor Actor, action, resourceID string, now time.Time) (Audit, error) {
	id, err := s.ids.New()
	if err != nil {
		return Audit{}, err
	}
	return Audit{ID: id, ActorID: actor.ID, Action: action, ResourceID: resourceID, RequestID: actor.RequestID, IPAddress: actor.IPAddress, Summary: map[string]any{}, CreatedAt: now}, nil
}
