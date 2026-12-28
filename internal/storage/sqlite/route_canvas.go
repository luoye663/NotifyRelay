package sqlite

import (
	"context"
	"database/sql"
	"math"

	"github.com/luoye663/NotifyRelay/internal/routing"
)

func (s RouteStore) LoadSet(ctx context.Context) (routing.Set, error) {
	var set routing.Set
	err := WithTx(ctx, s.DB.Read, func(tx *sql.Tx) error {
		var err error
		set, err = readRouteSet(ctx, tx)
		return err
	})
	return set, err
}

// 规则和布局共享同一个 SQLite 快照，防止读取到不对应的坐标和版本。
func readRouteSet(ctx context.Context, tx *sql.Tx) (routing.Set, error) {
	items, err := loadRoutes(ctx, tx, "")
	if err != nil {
		return routing.Set{}, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT rule_id,channel_id,x,y FROM route_canvas_nodes`)
	if err != nil {
		return routing.Set{}, err
	}
	defer rows.Close()
	byID := make(map[string]int, len(items))
	for i, r := range items {
		byID[r.ID] = i
	}
	var layout *routing.CanvasLayout
	for rows.Next() {
		var rule, channel sql.NullString
		var p routing.Point
		if err = rows.Scan(&rule, &channel, &p.X, &p.Y); err != nil {
			return routing.Set{}, err
		}
		if layout == nil {
			layout = &routing.CanvasLayout{Rules: make([]*routing.Point, len(items)), Channels: map[string]routing.Point{}}
		}
		if rule.Valid {
			layout.Rules[byID[rule.String]] = &p
		} else {
			layout.Channels[channel.String] = p
		}
	}
	if err = rows.Err(); err != nil {
		return routing.Set{}, err
	}
	return routing.NewSet(items, layout), nil
}

func validateLayout(ctx context.Context, tx *sql.Tx, layout *routing.CanvasLayout) error {
	valid := func(p routing.Point) bool { return math.Abs(p.X) <= 1e7 && math.Abs(p.Y) <= 1e7 }
	for _, p := range layout.Rules {
		if p != nil && !valid(*p) {
			return routing.ErrInvalid
		}
	}
	for id, pos := range layout.Channels {
		if !valid(pos) {
			return routing.ErrInvalid
		}
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE id=?)`, id).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return routing.ErrInvalid
		}
	}
	return nil
}

func saveLayout(ctx context.Context, tx *sql.Tx, set routing.Set) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM route_canvas_nodes`); err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `INSERT INTO route_canvas_nodes(rule_id,channel_id,x,y) VALUES(?,?,?,?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	for i, pos := range set.Layout.Rules {
		if pos != nil {
			if _, err = stmt.ExecContext(ctx, set.Items[i].ID, nil, pos.X, pos.Y); err != nil {
				return err
			}
		}
	}
	for id, pos := range set.Layout.Channels {
		if _, err = stmt.ExecContext(ctx, nil, id, pos.X, pos.Y); err != nil {
			return err
		}
	}
	return nil
}
