package storage

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/luoye663/NotifyRelay/internal/routing"
	"github.com/luoye663/NotifyRelay/internal/templates"
)

type RouteStore struct{ DB *Database }

func (s RouteStore) List(ctx context.Context) ([]routing.Rule, error) { return s.load(ctx, false) }
func (s RouteStore) LoadEnabled(ctx context.Context) ([]routing.Rule, error) {
	return s.load(ctx, true)
}
func (s RouteStore) Get(ctx context.Context, id string) (routing.Rule, error) {
	items, err := loadRoutes(ctx, s.DB.Read, `WHERE r.id=?`, id)
	if err != nil {
		return routing.Rule{}, err
	}
	if len(items) == 0 {
		return routing.Rule{}, routing.ErrNotFound
	}
	return items[0], nil
}
func (s RouteStore) load(ctx context.Context, enabled bool) ([]routing.Rule, error) {
	if enabled {
		return loadRoutes(ctx, s.DB.Read, `WHERE r.enabled=1`)
	}
	return loadRoutes(ctx, s.DB.Read, ``)
}

type routeReader interface {
	QueryContext(context.Context, string, ...any) (*sql.Rows, error)
}

func loadRoutes(ctx context.Context, db routeReader, where string, args ...any) ([]routing.Rule, error) {
	rows, err := db.QueryContext(ctx, `SELECT r.id,r.name,r.priority,r.enabled,r.stop_on_match,r.match_json,r.created_at_ms,r.updated_at_ms,t.id,t.channel_id,t.template_id,t.enabled,t.delivery_mode,t.delivery_priority,t.aggregate_window_ms,coalesce(t.aggregate_key_template,''),t.aggregate_max_items,t.aggregate_overflow,t.max_attempts_override,t.created_at_ms,t.updated_at_ms,c.name,c.provider_type,c.config_json,c.config_version,c.max_attempts,c.enabled,c.archived_at_ms,mt.provider_type,mt.format,coalesce(mt.subject_template,''),coalesce(mt.title_template,''),mt.body_template,mt.extra_template_json,mt.variable_definitions_json,mt.version,mt.enabled,mt.archived_at_ms FROM routing_rules r LEFT JOIN routing_rule_targets t ON t.rule_id=r.id AND t.retired=0 LEFT JOIN channels c ON c.id=t.channel_id LEFT JOIN message_templates mt ON mt.id=t.template_id `+where+` ORDER BY r.priority,r.created_at_ms,r.id,t.created_at_ms,t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []routing.Rule{}
	indexes := map[string]int{}
	for rows.Next() {
		rule := routing.Rule{Targets: []routing.Target{}}
		var match string
		var enabled, stop int
		var created, updated int64
		var targetID, channelID, templateID, mode, key, overflow, channelName, providerType, configJSON sql.NullString
		var targetEnabled, priority, window, maxItems, maxOverride, targetCreated, targetUpdated, configVersion, channelMax, channelEnabled, channelArchived sql.NullInt64
		var templateProvider, format, subject, title, body, extra, definitions sql.NullString
		var templateVersion, templateEnabled, templateArchived sql.NullInt64
		if err := rows.Scan(&rule.ID, &rule.Name, &rule.Priority, &enabled, &stop, &match, &created, &updated, &targetID, &channelID, &templateID, &targetEnabled, &mode, &priority, &window, &key, &maxItems, &overflow, &maxOverride, &targetCreated, &targetUpdated, &channelName, &providerType, &configJSON, &configVersion, &channelMax, &channelEnabled, &channelArchived, &templateProvider, &format, &subject, &title, &body, &extra, &definitions, &templateVersion, &templateEnabled, &templateArchived); err != nil {
			return nil, err
		}
		rule.Enabled, rule.StopOnMatch, rule.CreatedAt, rule.UpdatedAt = enabled == 1, stop == 1, fromMillis(created), fromMillis(updated)
		if err := json.Unmarshal([]byte(match), &rule.Match); err != nil {
			return nil, err
		}
		index, exists := indexes[rule.ID]
		if !exists {
			indexes[rule.ID] = len(items)
			items = append(items, rule)
			index = len(items) - 1
		}
		if targetID.Valid {
			target := routing.Target{ID: targetID.String, RuleID: rule.ID, ChannelID: channelID.String, TemplateID: templateID.String, Enabled: targetEnabled.Int64 == 1, DeliveryMode: mode.String, DeliveryPriority: int(priority.Int64), AggregateWindowMS: int(window.Int64), AggregateKeyTemplate: key.String, AggregateMaxItems: int(maxItems.Int64), AggregateOverflow: overflow.String, CreatedAt: fromMillis(targetCreated.Int64), UpdatedAt: fromMillis(targetUpdated.Int64), Channel: routing.ChannelSnapshot{ID: channelID.String, Name: channelName.String, ProviderType: providerType.String, ConfigJSON: configJSON.String, ConfigVersion: int(configVersion.Int64), MaxAttempts: int(channelMax.Int64), Enabled: channelEnabled.Int64 == 1, Archived: channelArchived.Valid}}
			if maxOverride.Valid {
				value := int(maxOverride.Int64)
				target.MaxAttemptsOverride = &value
			}
			target.Template = routing.TemplateSnapshot{ID: templateID.String, ProviderType: templateProvider.String, Version: int(templateVersion.Int64), Enabled: templateEnabled.Int64 == 1, Archived: templateArchived.Valid, Draft: templates.Draft{Format: format.String, SubjectTemplate: subject.String, TitleTemplate: title.String, BodyTemplate: body.String, ExtraTemplateFields: map[string]string{}}}
			// 保留目标自身的开关，通道暂时停用时保存草稿不会永久关闭该目标。
			target.UnavailableReason = unavailableReason(target)
			if extra.Valid && extra.String != "" {
				if err := json.Unmarshal([]byte(extra.String), &target.Template.Draft.ExtraTemplateFields); err != nil {
					return nil, err
				}
			}
			if definitions.Valid && definitions.String != "" {
				if err := json.Unmarshal([]byte(definitions.String), &target.Template.Draft.VariableDefinitions); err != nil {
					return nil, err
				}
			}
			items[index].Targets = append(items[index].Targets, target)
		}
	}
	return items, rows.Err()
}

func (s RouteStore) Create(ctx context.Context, rule routing.Rule, audit routing.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		if err := validateRouteDependencies(ctx, tx, rule); err != nil {
			return err
		}
		if err := insertRoute(ctx, tx, rule); err != nil {
			return err
		}
		return insertRouteAudit(ctx, tx, audit)
	})
}
func (s RouteStore) Update(ctx context.Context, rule routing.Rule, audit routing.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		if err := validateRouteDependencies(ctx, tx, rule); err != nil {
			return err
		}
		if err := updateRoute(ctx, tx, rule); err != nil {
			return err
		}
		return insertRouteAudit(ctx, tx, audit)
	})
}
func (s RouteStore) Delete(ctx context.Context, id string, audit routing.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		if err := deleteRoute(ctx, tx, id); err != nil {
			return err
		}
		return insertRouteAudit(ctx, tx, audit)
	})
}
func (s RouteStore) Reorder(ctx context.Context, ids []string, now time.Time, audit routing.Audit) error {
	return s.DB.RoutingConfigTx(ctx, func(tx *sql.Tx) error {
		seen := map[string]bool{}
		for index, id := range ids {
			if seen[id] {
				return routing.ErrInvalid
			}
			seen[id] = true
			result, err := tx.ExecContext(ctx, `UPDATE routing_rules SET priority=?,updated_at_ms=? WHERE id=?`, (index+1)*10, millis(now), id)
			if err != nil {
				return err
			}
			n, _ := result.RowsAffected()
			if n != 1 {
				return routing.ErrNotFound
			}
		}
		return insertRouteAudit(ctx, tx, audit)
	})
}

func validateRouteDependencies(ctx context.Context, tx *sql.Tx, rule routing.Rule) error {
	var enabledCount int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM routing_rules WHERE enabled=1 AND id<>?`, rule.ID).Scan(&enabledCount); err != nil {
		return err
	}
	if rule.Enabled && enabledCount >= routing.MaxEnabledRules {
		return routing.ErrInvalid
	}
	for _, target := range rule.Targets {
		var channelProvider string
		var channelArchived sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT provider_type,archived_at_ms FROM channels WHERE id=?`, target.ChannelID).Scan(&channelProvider, &channelArchived); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: channel", routing.ErrInvalid)
		} else if err != nil {
			return err
		} else if channelArchived.Valid {
			return fmt.Errorf("%w: archived channel", routing.ErrInvalid)
		}
		var templateProvider string
		var templateEnabled int
		var archived sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT provider_type,enabled,archived_at_ms FROM message_templates WHERE id=?`, target.TemplateID).Scan(&templateProvider, &templateEnabled, &archived); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("%w: template", routing.ErrInvalid)
		} else if err != nil {
			return err
		}
		if archived.Valid || templateEnabled != 1 || templateProvider != channelProvider {
			return fmt.Errorf("%w: channel template", routing.ErrInvalid)
		}
	}
	return nil
}
func insertRoute(ctx context.Context, tx *sql.Tx, rule routing.Rule) error {
	match, err := json.Marshal(rule.Match)
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO routing_rules(id,name,priority,enabled,stop_on_match,match_json,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?)`, rule.ID, rule.Name, rule.Priority, boolInt(rule.Enabled), boolInt(rule.StopOnMatch), string(match), millis(rule.CreatedAt), millis(rule.UpdatedAt)); err != nil {
		return err
	}
	for _, target := range rule.Targets {
		if err = insertTarget(ctx, tx, target); err != nil {
			return err
		}
	}
	return nil
}
func insertTarget(ctx context.Context, tx *sql.Tx, target routing.Target) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO routing_rule_targets(id,rule_id,channel_id,template_id,enabled,delivery_mode,delivery_priority,aggregate_window_ms,aggregate_key_template,aggregate_max_items,aggregate_overflow,max_attempts_override,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, target.ID, target.RuleID, target.ChannelID, target.TemplateID, boolInt(target.Enabled), target.DeliveryMode, target.DeliveryPriority, nullInt(target.AggregateWindowMS), nullString(target.AggregateKeyTemplate), target.AggregateMaxItems, target.AggregateOverflow, nullableInt(target.MaxAttemptsOverride), millis(target.CreatedAt), millis(target.UpdatedAt))
	return err
}
func updateTarget(ctx context.Context, tx *sql.Tx, target routing.Target) error {
	_, err := tx.ExecContext(ctx, `UPDATE routing_rule_targets SET channel_id=?,template_id=?,enabled=?,delivery_mode=?,delivery_priority=?,aggregate_window_ms=?,aggregate_key_template=?,aggregate_max_items=?,aggregate_overflow=?,max_attempts_override=?,updated_at_ms=? WHERE id=? AND rule_id=?`, target.ChannelID, target.TemplateID, boolInt(target.Enabled), target.DeliveryMode, target.DeliveryPriority, nullInt(target.AggregateWindowMS), nullString(target.AggregateKeyTemplate), target.AggregateMaxItems, target.AggregateOverflow, nullableInt(target.MaxAttemptsOverride), millis(target.UpdatedAt), target.ID, target.RuleID)
	return err
}
func targetPlaceholders(items []routing.Target) string {
	if len(items) == 0 {
		return `''`
	}
	return strings.TrimSuffix(strings.Repeat("?,", len(items)), ",")
}
func targetArgs(rule routing.Rule) []any {
	args := []any{millis(rule.UpdatedAt), rule.ID}
	for _, item := range rule.Targets {
		args = append(args, item.ID)
	}
	return args
}
func insertRouteAudit(ctx context.Context, tx *sql.Tx, item routing.Audit) error {
	summary, err := json.Marshal(item.Summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,?,'route',?,?,?,?,?)`, item.ID, nullString(item.ActorID), item.Action, nullString(item.ResourceID), nullString(item.RequestID), nullString(item.IPAddress), string(summary), millis(item.CreatedAt))
	return err
}
func nullInt(value int) any {
	if value == 0 {
		return nil
	}
	return value
}
func nullableInt(value *int) any {
	if value == nil {
		return nil
	}
	return *value
}

func updateRoute(ctx context.Context, tx *sql.Tx, rule routing.Rule) error {
	match, _ := json.Marshal(rule.Match)
	result, err := tx.ExecContext(ctx, `UPDATE routing_rules SET name=?,priority=?,enabled=?,stop_on_match=?,match_json=?,updated_at_ms=? WHERE id=?`, rule.Name, rule.Priority, boolInt(rule.Enabled), boolInt(rule.StopOnMatch), string(match), millis(rule.UpdatedAt), rule.ID)
	if err != nil {
		return err
	}
	affected, _ := result.RowsAffected()
	if affected == 0 {
		return routing.ErrNotFound
	}
	for _, target := range rule.Targets {
		var owner string
		var retired bool
		ownerErr := tx.QueryRowContext(ctx, `SELECT rule_id,retired FROM routing_rule_targets WHERE id=?`, target.ID).Scan(&owner, &retired)
		if ownerErr == nil && (owner != rule.ID || retired) {
			return routing.ErrInvalid
		}
		if ownerErr != nil && !errors.Is(ownerErr, sql.ErrNoRows) {
			return ownerErr
		}
		if ownerErr == nil {
			if err = updateTarget(ctx, tx, target); err != nil {
				return err
			}
		} else if err = insertTarget(ctx, tx, target); err != nil {
			return err
		} else if target.PreviousID != "" {
			// 单条规则编辑和不带布局的整组保存也需要保留手动改接的终点。
			if _, err = tx.ExecContext(ctx, `UPDATE route_canvas_target_nodes SET target_id=? WHERE target_id=?`, target.ID, target.PreviousID); err != nil {
				return err
			}
		}
	}
	// 摘要桶仍引用移除的目标。保留当时的投递配置，并与用户主动停用的目标区分。
	if _, err = tx.ExecContext(ctx, `UPDATE routing_rule_targets SET retired=1,enabled=0,updated_at_ms=? WHERE rule_id=? AND retired=0 AND id NOT IN (`+targetPlaceholders(rule.Targets)+`)`, targetArgs(rule)...); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM route_canvas_target_nodes WHERE target_id IN (SELECT id FROM routing_rule_targets WHERE rule_id=? AND retired=1)`, rule.ID); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `DELETE FROM routing_rule_targets WHERE rule_id=? AND retired=1 AND NOT EXISTS (SELECT 1 FROM digest_buckets b WHERE b.route_target_id=routing_rule_targets.id)`, rule.ID); err != nil {
		return err
	}
	return nil
}

func deleteRoute(ctx context.Context, tx *sql.Tx, id string) error {
	var references int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM digest_buckets b JOIN routing_rule_targets t ON t.id=b.route_target_id WHERE t.rule_id=?`, id).Scan(&references); err != nil {
		return err
	}
	if references > 0 {
		return routing.ErrInUse
	}
	result, err := tx.ExecContext(ctx, `DELETE FROM routing_rules WHERE id=?`, id)
	if err != nil {
		return err
	}
	n, _ := result.RowsAffected()
	if n == 0 {
		return routing.ErrNotFound
	}
	return nil
}
