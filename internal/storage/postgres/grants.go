package postgres

import (
	"context"
	"database/sql"

	"github.com/jackc/pgx/v5"
)

func GrantRuntime(ctx context.Context, tx *sql.Tx, role string) error {
	var same bool
	if err := tx.QueryRowContext(ctx, "SELECT current_user::text=?", role).Scan(&same); err != nil {
		return err
	}
	if same {
		return nil
	}
	// 角色名来自实际业务连接，仍按标识符引用，禁止把 URL 字段拼入 SQL。
	ident := pgx.Identifier{role}.Sanitize()
	_, err := tx.ExecContext(ctx, `GRANT USAGE ON SCHEMA notifyrelay TO `+ident+`;
GRANT SELECT, INSERT, UPDATE, DELETE ON ALL TABLES IN SCHEMA notifyrelay TO `+ident+`;
REVOKE INSERT, UPDATE, DELETE ON schema_migrations, installation FROM `+ident+`;
GRANT USAGE, SELECT ON ALL SEQUENCES IN SCHEMA notifyrelay TO `+ident)
	return err
}
