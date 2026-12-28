package routing

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
)

var ErrSetConflict = errors.New("routing configuration changed")

// RuleError 保留画布序号，未保存的规则还没有可供客户端定位的 ID。
type RuleError struct {
	Index int
	Err   error
}

func (e *RuleError) Error() string { return fmt.Sprintf("rule %d: %v", e.Index+1, e.Err) }
func (e *RuleError) Unwrap() error { return e.Err }

type Point struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type ChannelNode struct {
	Point
	ChannelID string `json:"channel_id"`
}

type CanvasLayout struct {
	// 与 items 逐项对应，草稿中新规则的 ID 由服务端在保存时分配。
	Rules []*Point `json:"rules"`
	// 连线按请求中的规则和目标顺序记录，新建或变更目标会在保存时分配新 ID。
	ChannelNodes map[string]ChannelNode `json:"channel_nodes"`
	TargetNodes  [][]string             `json:"target_nodes"`
}

type Set struct {
	Layout     *CanvasLayout `json:"layout,omitempty"`
	Version    string        `json:"version"`
	Items      []Rule        `json:"items"`
	DeletedIDs []string      `json:"deleted_ids,omitempty"`
}

// 版本由同一份查询结果计算。进程重启会重置内存 revision，不能用它保护整组覆盖。
func NewSet(items []Rule, layout *CanvasLayout) Set {
	set := Set{Items: items, Layout: layout}
	raw, _ := json.Marshal(set)
	sum := sha256.Sum256(raw)
	set.Version = hex.EncodeToString(sum[:])
	return set
}

type RuleTrace struct {
	Status     string        `json:"status"`
	Conditions []MatchDetail `json:"conditions,omitempty"`
	Targets    []TargetTrace `json:"targets,omitempty"`
	Stop       bool          `json:"stop,omitempty"`
	StoppedBy  int           `json:"stopped_by,omitempty"`
}
type TargetTrace struct {
	Status    string `json:"status"`
	FirstRule int    `json:"first_rule,omitempty"`
}
type SetTrace struct {
	Rules   []RuleTrace `json:"rules"`
	Targets []Target    `json:"targets"`
}
type Comparison struct {
	Current SetTrace `json:"current"`
	Draft   SetTrace `json:"draft"`
}

type SetResult struct {
	Current  []Rule
	Draft    Set
	Compiled []CompiledRule
}
type PrepareSet func([]Rule, Set) error

func (s *Service) prepareSet(current []Rule, set Set) error {
	if set.Items == nil {
		return invalid("missing items")
	}
	if layout := set.Layout; layout != nil && (layout.Rules == nil || len(layout.Rules) != len(set.Items)) {
		return invalid("canvas layout")
	}
	remaining := make(map[string]Rule, len(current))
	for _, rule := range current {
		remaining[rule.ID] = rule
	}
	for _, id := range set.DeletedIDs {
		if _, ok := remaining[id]; !ok {
			return invalid("deleted rule")
		}
		delete(remaining, id)
	}
	now := s.clock.Now().Truncate(time.Millisecond)
	enabled := 0
	for i := range set.Items {
		r := &set.Items[i]
		old, exists := remaining[r.ID]
		if r.ID == "" {
			id, err := s.ids.New()
			if err != nil {
				return err
			}
			r.ID, r.CreatedAt = id, now
		} else {
			if !exists {
				return invalid("unknown or duplicate rule")
			}
			delete(remaining, r.ID)
			r.CreatedAt = old.CreatedAt
		}
		r.Name, r.UpdatedAt = strings.TrimSpace(r.Name), now
		if r.Enabled {
			enabled++
			if enabled > MaxEnabledRules {
				return &RuleError{Index: i, Err: invalid("enabled rule limit")}
			}
		}
		// 匹配顺序与节点坐标无关。相同优先级沿用存量规则的创建顺序。
		if i > 0 && !inOrder(set.Items[i-1], *r) {
			return invalid("rule order")
		}
		owned := map[string]Target{}
		for _, t := range old.Targets {
			owned[t.ID] = t
		}
		for j := range r.Targets {
			t := &r.Targets[j]
			t.UnavailableReason = ""
			applyTargetDefaults(t)
			if t.ID != "" {
				if _, ok := owned[t.ID]; !ok {
					return invalid("unknown or duplicate target")
				}
				delete(owned, t.ID)
			}
		}
		resetChangedTargetIDs(old.Targets, r.Targets)
		if err := s.prepareTargets(r, now); err != nil {
			return err
		}
		if _, err := Compile(*r); err != nil {
			return &RuleError{Index: i, Err: err}
		}
	}
	// 要求显式删除，防止筛选、分页或客户端漏传导致整组误删。
	if len(remaining) != 0 {
		return invalid("incomplete rule set")
	}
	return nil
}

func inOrder(a, b Rule) bool {
	if a.Priority != b.Priority {
		return a.Priority < b.Priority
	}
	if !a.CreatedAt.Equal(b.CreatedAt) {
		return a.CreatedAt.Before(b.CreatedAt)
	}
	return a.ID < b.ID
}

func traceSet(items []Rule, message Message) (SetTrace, error) {
	// 改动目标可能生成新 ID。按数据库的创建时间和 ID 排序后去重，再把解释映射回画布顺序。
	positions := make(map[string]int)
	compiled := make([]CompiledRule, len(items))
	for i, r := range items {
		if !r.Enabled {
			continue
		}
		for j, t := range r.Targets {
			positions[t.ID] = j
		}
		r.Targets = slices.Clone(r.Targets)
		slices.SortStableFunc(r.Targets, func(a, b Target) int {
			if n := a.CreatedAt.Compare(b.CreatedAt); n != 0 {
				return n
			}
			return strings.Compare(a.ID, b.ID)
		})
		c, err := Compile(r)
		if err != nil {
			return SetTrace{}, err
		}
		compiled[i] = c
	}
	trace := make([]RuleTrace, len(items))
	result := evaluate(compiled, message, trace)
	for i, step := range trace {
		if len(step.Targets) < 2 {
			continue
		}
		mapped := make([]TargetTrace, len(step.Targets))
		for j, t := range compiled[i].Targets {
			mapped[positions[t.ID]] = step.Targets[j]
		}
		trace[i].Targets = mapped
	}
	return SetTrace{Rules: trace, Targets: result.Targets}, nil
}

func (set Set) clone() Set {
	set.Items = slices.Clone(set.Items)
	for i := range set.Items {
		set.Items[i].Targets = slices.Clone(set.Items[i].Targets)
	}
	return set
}

func (s *Service) PreviewSet(ctx context.Context, set Set, message Message) (Comparison, error) {
	result, err := s.store.RouteSet(ctx, set.clone(), nil, s.prepareSet)
	if err != nil {
		return Comparison{}, err
	}
	current, err := traceSet(result.Current, message)
	if err != nil {
		return Comparison{}, err
	}
	draft, err := traceSet(result.Draft.Items, message)
	return Comparison{Current: current, Draft: draft}, err
}

func (s *Service) LoadSet(ctx context.Context) (Set, error) { return s.store.LoadSet(ctx) }

func (s *Service) ApplySet(ctx context.Context, set Set, actor Actor) (Set, error) {
	audit, err := s.audit(actor, "route.apply", "set", s.clock.Now())
	if err != nil {
		return Set{}, err
	}
	audit.Summary = map[string]any{"rules": len(set.Items), "deleted": len(set.DeletedIDs)}
	// 与通道、模板变更触发的 Reload 串行，避免较旧快照在提交后覆盖新配置。
	s.registry.mu.Lock()
	defer s.registry.mu.Unlock()
	result, err := s.store.RouteSet(ctx, set.clone(), &audit, s.prepareSet)
	if err != nil {
		return Set{}, err
	}
	s.registry.publish(result.Compiled)
	return result.Draft, nil
}
