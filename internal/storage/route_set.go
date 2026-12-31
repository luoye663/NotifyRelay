package storage

import (
	"context"
	"database/sql"
	"errors"
	"reflect"
	"slices"

	"github.com/luoye663/NotifyRelay/internal/routing"
)

func unavailableReason(t routing.Target) string {
	switch {
	case t.Channel.Archived:
		return "channel_archived"
	case !t.Channel.Enabled:
		return "channel_disabled"
	case t.Template.Archived:
		return "template_archived"
	case !t.Template.Enabled:
		return "template_disabled"
	}
	return ""
}

// 试算使用只读事务；保存事务在写连接上重读版本，避免并发编辑穿过检查。
func (s RouteStore) RouteSet(ctx context.Context, set routing.Set, audit *routing.Audit, prepare routing.PrepareSet) (routing.SetResult, error) {
	var result routing.SetResult
	apply := func(tx *sql.Tx) error {
		base, err := readRouteSet(ctx, tx)
		current := base.Items
		if err != nil {
			return err
		}
		if set.Version == "" {
			return routing.ErrInvalid
		}
		if base.Version != set.Version {
			return routing.ErrSetConflict
		}
		if err = prepare(current, set); err != nil {
			return err
		}
		if set.Layout != nil {
			if err = validateLayout(ctx, tx, set); err != nil {
				return err
			}
		}
		old := map[string]routing.Rule{}
		for _, r := range current {
			old[r.ID] = r
		}
		for i := range set.Items {
			rule := &set.Items[i]
			if err = resolveTargets(ctx, tx, rule, old[rule.ID]); err != nil {
				return &routing.RuleError{Index: i, Err: err}
			}
		}
		if audit == nil {
			result.Current, result.Draft = current, set
			return nil
		}
		for _, id := range set.DeletedIDs {
			if err = deleteRoute(ctx, tx, id); err != nil {
				return err
			}
		}
		for _, r := range set.Items {
			if before, exists := old[r.ID]; exists {
				// 目标配置变化会更换 ID。普通调序无需逐一更新目标或刷新未改动规则的时间戳。
				if sameRuleBody(before, r) {
					if before.Priority == r.Priority {
						continue
					}
					_, err = tx.ExecContext(ctx, `UPDATE routing_rules SET priority=?,updated_at_ms=? WHERE id=?`, r.Priority, millis(r.UpdatedAt), r.ID)
				} else {
					err = updateRoute(ctx, tx, r)
				}
			} else {
				err = insertRoute(ctx, tx, r)
			}
			if err != nil {
				return err
			}
		}
		if set.Layout != nil {
			if err = saveLayout(ctx, tx, set); err != nil {
				return err
			}
		}
		// 按实际加载顺序编译完整快照，失败时规则、布局和审计一并回滚。
		result.Draft, err = readRouteSet(ctx, tx)
		if err != nil {
			return err
		}
		enabled := make([]routing.Rule, 0, len(result.Draft.Items))
		for _, rule := range result.Draft.Items {
			if rule.Enabled {
				enabled = append(enabled, rule)
			}
		}
		result.Compiled, err = routing.CompileEnabled(enabled)
		if err != nil {
			return err
		}
		return insertRouteAudit(ctx, tx, *audit)
	}
	var err error
	if audit == nil {
		err = withOptions(ctx, s.DB.Read, s.DB.snapshot(), apply)
	} else {
		err = s.DB.RoutingConfigTx(ctx, apply)
	}
	return result, err
}

func sameRuleBody(a, b routing.Rule) bool {
	return a.Name == b.Name && a.Enabled == b.Enabled && a.StopOnMatch == b.StopOnMatch &&
		reflect.DeepEqual(a.Match, b.Match) && slices.EqualFunc(a.Targets, b.Targets, func(left, right routing.Target) bool {
		return left.ID == right.ID && left.Enabled == right.Enabled
	})
}

func resolveTargets(ctx context.Context, tx *sql.Tx, rule *routing.Rule, before routing.Rule) error {
	stored := map[string]routing.Target{}
	for _, t := range before.Targets {
		stored[t.ID] = t
	}
	for j := range rule.Targets {
		t := &rule.Targets[j]
		// 已有目标可能引用后来归档的通道，仍可保留原配置并解释跳过原因。
		if existing, ok := stored[t.ID]; ok {
			t.CreatedAt = existing.CreatedAt
			t.UnavailableReason = existing.UnavailableReason
			if !existing.Enabled && t.Enabled && t.UnavailableReason != "" && t.UnavailableReason != "channel_disabled" {
				return routing.ErrInvalid
			}
			continue
		}
		err := tx.QueryRowContext(ctx, `SELECT c.enabled FROM channels c JOIN message_templates mt ON mt.provider_type=c.provider_type
      WHERE c.id=? AND mt.id=? AND c.archived_at_ms IS NULL AND mt.enabled=1 AND mt.archived_at_ms IS NULL`,
			t.ChannelID, t.TemplateID).Scan(&t.Channel.Enabled)
		if errors.Is(err, sql.ErrNoRows) {
			return routing.ErrInvalid
		}
		if err != nil {
			return err
		}
		if !t.Channel.Enabled {
			t.UnavailableReason = "channel_disabled"
		}
	}
	return nil
}
