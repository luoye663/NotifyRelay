package storage

import (
	"context"
	"database/sql"
	"math"
	"strings"

	"github.com/luoye663/NotifyRelay/internal/routing"
)

func (s RouteStore) LoadSet(ctx context.Context) (routing.Set, error) {
	var set routing.Set
	err := withOptions(ctx, s.DB.Read, s.DB.snapshot(), func(tx *sql.Tx) error {
		var err error
		set, err = readRouteSet(ctx, tx)
		return err
	})
	return set, err
}

func newLayout(items []routing.Rule) *routing.CanvasLayout {
	layout := &routing.CanvasLayout{
		Rules:        make([]*routing.Point, len(items)),
		ChannelNodes: map[string]routing.ChannelNode{},
		TargetNodes:  make([][]string, len(items)),
	}
	for i, rule := range items {
		layout.TargetNodes[i] = make([]string, len(rule.Targets))
	}
	return layout
}

// 规则和布局共享同一个数据库快照，防止读取到不对应的坐标和版本。
func readRouteSet(ctx context.Context, tx *sql.Tx) (routing.Set, error) {
	items, err := loadRoutes(ctx, tx, "")
	if err != nil {
		return routing.Set{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT n.rule_id,n.node_id,n.channel_id,n.x,n.y,t.target_id
 FROM route_canvas_nodes n LEFT JOIN route_canvas_target_nodes t ON t.node_id=n.node_id`)
	if err != nil {
		return routing.Set{}, err
	}
	defer rows.Close()
	byID := make(map[string]int, len(items))
	type index struct{ rule, target int }
	targets := map[string]index{}
	for i, r := range items {
		byID[r.ID] = i
		for j, target := range r.Targets {
			targets[target.ID] = index{i, j}
		}
	}
	var layout *routing.CanvasLayout
	for rows.Next() {
		var rule, node, channel, target sql.NullString
		var p routing.Point
		if err = rows.Scan(&rule, &node, &channel, &p.X, &p.Y, &target); err != nil {
			return routing.Set{}, err
		}
		if layout == nil {
			layout = newLayout(items)
		}
		if rule.Valid {
			layout.Rules[byID[rule.String]] = &p
			continue
		}
		layout.ChannelNodes[node.String] = routing.ChannelNode{ChannelID: channel.String, Point: p}
		if pos, ok := targets[target.String]; ok && target.Valid {
			layout.TargetNodes[pos.rule][pos.target] = node.String
		}
	}
	if err = rows.Err(); err != nil {
		return routing.Set{}, err
	}
	return routing.NewSet(items, layout), nil
}

func validateLayout(ctx context.Context, tx *sql.Tx, set routing.Set) error {
	layout := set.Layout
	if layout.ChannelNodes == nil || layout.TargetNodes == nil || len(layout.TargetNodes) != len(set.Items) {
		return routing.ErrInvalid
	}
	valid := func(p routing.Point) bool { return math.Abs(p.X) <= 1e7 && math.Abs(p.Y) <= 1e7 }
	checked := map[string]bool{}
	for id, node := range layout.ChannelNodes {
		if strings.TrimSpace(id) == "" || len(id) > 256 || !valid(node.Point) {
			return routing.ErrInvalid
		}
		if checked[node.ChannelID] {
			continue
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE id=?)`, node.ChannelID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return routing.ErrInvalid
		}
		checked[node.ChannelID] = true
	}
	for i, rule := range set.Items {
		if p := layout.Rules[i]; p != nil && !valid(*p) {
			return routing.ErrInvalid
		}
		if layout.TargetNodes[i] == nil || len(layout.TargetNodes[i]) != len(rule.Targets) {
			return routing.ErrInvalid
		}
		for j, id := range layout.TargetNodes[i] {
			// 单条新增的目标可能尚未在画布上摆放，空字符串留给控制台自动布局。
			if id == "" {
				continue
			}
			node, ok := layout.ChannelNodes[id]
			if !ok || node.ChannelID != rule.Targets[j].ChannelID {
				return &routing.RuleError{Index: i, Err: routing.ErrInvalid}
			}
		}
	}
	return nil
}

func saveLayout(ctx context.Context, tx *sql.Tx, set routing.Set) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM route_canvas_nodes`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO route_canvas_nodes(rule_id,node_id,channel_id,x,y) VALUES(?,?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, pos := range set.Layout.Rules {
		if pos != nil {
			if _, err = stmt.ExecContext(ctx, set.Items[i].ID, nil, nil, pos.X, pos.Y); err != nil {
				return err
			}
		}
	}
	for id, node := range set.Layout.ChannelNodes {
		if _, err = stmt.ExecContext(ctx, nil, id, node.ChannelID, node.X, node.Y); err != nil {
			return err
		}
	}
	link, err := tx.PrepareContext(ctx, `INSERT INTO route_canvas_target_nodes(target_id,node_id) VALUES(?,?)`)
	if err != nil {
		return err
	}
	defer link.Close()
	for i, row := range set.Layout.TargetNodes {
		for j, id := range row {
			if id != "" {
				if _, err = link.ExecContext(ctx, set.Items[i].Targets[j].ID, id); err != nil {
					return err
				}
			}
		}
	}
	return nil
}
