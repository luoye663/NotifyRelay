package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
)

type AuthStore struct{ DB *Database }

func (s AuthStore) AdminCount(ctx context.Context) (int, error) {
	var count int
	err := s.DB.Read.QueryRowContext(ctx, "SELECT count(*) FROM admin_users").Scan(&count)
	return count, err
}

func (s AuthStore) Setup(ctx context.Context, user auth.User, session auth.Session, audit auth.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		var count int
		if err := tx.QueryRowContext(ctx, "SELECT count(*) FROM admin_users").Scan(&count); err != nil {
			return err
		}
		if count != 0 {
			return auth.ErrSetupComplete
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO admin_users(id,username,password_hash,enabled,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?)`, user.ID, user.Username, user.PasswordHash, 1, millis(user.CreatedAt), millis(user.CreatedAt)); err != nil {
			return err
		}
		if err := insertSession(ctx, tx, session); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

func (s AuthStore) UserByUsername(ctx context.Context, username string) (auth.User, error) {
	var user auth.User
	var enabled int
	var locked sql.NullInt64
	var created int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT id,username,password_hash,enabled,failed_login_count,locked_until_ms,created_at_ms FROM admin_users WHERE username=?`, username).Scan(&user.ID, &user.Username, &user.PasswordHash, &enabled, &user.FailedLoginCount, &locked, &created)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.User{}, auth.ErrNotFound
	}
	if err != nil {
		return auth.User{}, err
	}
	user.Enabled = enabled == 1
	user.CreatedAt = fromMillis(created)
	if locked.Valid {
		value := fromMillis(locked.Int64)
		user.LockedUntil = &value
	}
	return user, nil
}

func (s AuthStore) RecordLoginFailure(ctx context.Context, userID string, now, lockedUntil time.Time) (int, error) {
	var count int
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE admin_users SET failed_login_count=failed_login_count+1,locked_until_ms=CASE WHEN failed_login_count+1>=5 THEN ? ELSE locked_until_ms END,updated_at_ms=? WHERE id=?`, millis(lockedUntil), millis(now), userID); err != nil {
			return err
		}
		return tx.QueryRowContext(ctx, "SELECT failed_login_count FROM admin_users WHERE id=?", userID).Scan(&count)
	})
	return count, err
}

func (s AuthStore) RecordAudit(ctx context.Context, audit auth.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error { return insertAudit(ctx, tx, audit) })
}

func (s AuthStore) LoginSuccess(ctx context.Context, userID string, session auth.Session, audit auth.Audit, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE admin_users SET failed_login_count=0,locked_until_ms=NULL,last_login_at_ms=?,updated_at_ms=? WHERE id=?`, millis(now), millis(now), userID); err != nil {
			return err
		}
		if err := insertSession(ctx, tx, session); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

func (s AuthStore) SessionByTokenHash(ctx context.Context, hash []byte) (auth.Session, error) {
	var item auth.Session
	var created, last, expires int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT s.id,s.user_id,u.username,s.token_hash,s.csrf_token_hash,coalesce(s.ip_address,''),coalesce(s.user_agent,''),s.created_at_ms,s.last_seen_at_ms,s.expires_at_ms FROM admin_sessions s JOIN admin_users u ON u.id=s.user_id WHERE s.token_hash=? AND u.enabled=1`, hash).Scan(&item.ID, &item.UserID, &item.Username, &item.TokenHash, &item.CSRFHash, &item.IPAddress, &item.UserAgent, &created, &last, &expires)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.Session{}, auth.ErrUnauthorized
	}
	item.CreatedAt = fromMillis(created)
	item.LastSeenAt = fromMillis(last)
	item.ExpiresAt = fromMillis(expires)
	return item, err
}
func (s AuthStore) TouchSession(ctx context.Context, id string, now time.Time) error {
	_, err := s.DB.Write.ExecContext(ctx, "UPDATE admin_sessions SET last_seen_at_ms=? WHERE id=?", millis(now), id)
	return err
}

func (s AuthStore) DeleteSession(ctx context.Context, userID, id string, audit auth.Audit) (bool, error) {
	deleted := false
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE id=? AND user_id=?", id, userID)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		deleted = affected == 1
		if !deleted {
			return nil
		}
		return insertAudit(ctx, tx, audit)
	})
	return deleted, err
}

func (s AuthStore) ListSessions(ctx context.Context, userID string, now time.Time) ([]auth.Session, error) {
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT id,coalesce(ip_address,''),coalesce(user_agent,''),created_at_ms,last_seen_at_ms,expires_at_ms FROM admin_sessions WHERE user_id=? AND expires_at_ms>? ORDER BY created_at_ms DESC`, userID, now.UnixMilli())
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []auth.Session{}
	for rows.Next() {
		var item auth.Session
		var created, last, expires int64
		if err := rows.Scan(&item.ID, &item.IPAddress, &item.UserAgent, &created, &last, &expires); err != nil {
			return nil, err
		}
		item.UserID = userID
		item.CreatedAt = fromMillis(created)
		item.LastSeenAt = fromMillis(last)
		item.ExpiresAt = fromMillis(expires)
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s AuthStore) ChangePassword(ctx context.Context, userID, currentID, passwordHash string, csrfHash []byte, audit auth.Audit, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE admin_users SET password_hash=?,updated_at_ms=? WHERE id=?", passwordHash, millis(now), userID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "DELETE FROM admin_sessions WHERE user_id=? AND id<>?", userID, currentID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, "UPDATE admin_sessions SET csrf_token_hash=?,last_seen_at_ms=? WHERE id=? AND user_id=?", csrfHash, millis(now), currentID, userID); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

func (s AuthStore) ListAPITokens(ctx context.Context) ([]auth.APIToken, error) {
	rows, err := s.DB.Read.QueryContext(ctx, apiTokenSelect+` ORDER BY created_at_ms DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []auth.APIToken{}
	for rows.Next() {
		item, err := scanAPIToken(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s AuthStore) CreateAPIToken(ctx context.Context, item auth.APIToken, audit auth.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if err := validateAllowedChannels(ctx, tx, item.AllowedChannelIDs); err != nil {
			return err
		}
		scopes, _ := json.Marshal(item.Scopes)
		allowed, _ := json.Marshal(item.AllowedChannelIDs)
		if _, err := tx.ExecContext(ctx, `INSERT INTO api_tokens(id,name,token_prefix,token_hash,enabled,scopes_json,allowed_channel_ids_json,default_route_key,reject_if_no_route,rate_per_second,burst,expires_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.Prefix, item.Hash, boolInt(item.Enabled), string(scopes), string(allowed), nullString(item.DefaultRouteKey), boolInt(item.RejectIfNoRoute), item.RatePerSecond, item.Burst, nullableMillis(item.ExpiresAt), millis(item.CreatedAt), millis(item.UpdatedAt)); err != nil {
			return err
		}
		return insertAudit(ctx, tx, audit)
	})
}

func (s AuthStore) UpdateAPIToken(ctx context.Context, item auth.APIToken, audit auth.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if err := validateAllowedChannels(ctx, tx, item.AllowedChannelIDs); err != nil {
			return err
		}
		scopes, _ := json.Marshal(item.Scopes)
		allowed, _ := json.Marshal(item.AllowedChannelIDs)
		result, err := tx.ExecContext(ctx, `UPDATE api_tokens SET name=?,scopes_json=?,allowed_channel_ids_json=?,default_route_key=?,reject_if_no_route=?,rate_per_second=?,burst=?,enabled=?,expires_at_ms=?,updated_at_ms=? WHERE id=? AND revoked_at_ms IS NULL`, item.Name, string(scopes), string(allowed), nullString(item.DefaultRouteKey), boolInt(item.RejectIfNoRoute), item.RatePerSecond, item.Burst, boolInt(item.Enabled), nullableMillis(item.ExpiresAt), millis(item.UpdatedAt), item.ID)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return auth.ErrNotFound
		}
		return insertAudit(ctx, tx, audit)
	})
}
func validateAllowedChannels(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		var archived sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT archived_at_ms FROM channels WHERE id=?`, id).Scan(&archived); errors.Is(err, sql.ErrNoRows) {
			return errors.New("allowed_channel_ids contains an unknown channel")
		} else if err != nil {
			return err
		} else if archived.Valid {
			return errors.New("allowed_channel_ids contains an archived channel")
		}
	}
	return nil
}
func (s AuthStore) RotateAPIToken(ctx context.Context, item auth.APIToken, audit auth.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE api_tokens SET token_prefix=?,token_hash=?,last_used_at_ms=NULL,updated_at_ms=? WHERE id=? AND revoked_at_ms IS NULL`, item.Prefix, item.Hash, millis(item.UpdatedAt), item.ID)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return auth.ErrNotFound
		}
		return insertAudit(ctx, tx, audit)
	})
}
func (s AuthStore) RevokeAPIToken(ctx context.Context, id string, audit auth.Audit, now time.Time) (bool, error) {
	changed := false
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE api_tokens SET enabled=0,revoked_at_ms=?,updated_at_ms=? WHERE id=? AND revoked_at_ms IS NULL`, millis(now), millis(now), id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		changed = affected == 1
		if !changed {
			return nil
		}
		return insertAudit(ctx, tx, audit)
	})
	return changed, err
}
func (s AuthStore) DeleteAPIToken(ctx context.Context, id string, audit auth.Audit, minRevokedBefore time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		var revokedAt sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT revoked_at_ms FROM api_tokens WHERE id=?`, id).Scan(&revokedAt); errors.Is(err, sql.ErrNoRows) {
			return auth.ErrNotFound
		} else if err != nil {
			return err
		}
		if !revokedAt.Valid {
			return auth.ErrTokenNotRevoked
		}
		if fromMillis(revokedAt.Int64).After(minRevokedBefore) {
			return auth.ErrTokenDeleteCooldown
		}
		if _, err := tx.ExecContext(ctx, `UPDATE messages SET api_token_id=NULL WHERE api_token_id=?`, id); err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM api_tokens WHERE id=? AND revoked_at_ms IS NOT NULL`, id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return auth.ErrNotFound
		}
		return insertAudit(ctx, tx, audit)
	})
}
func (s AuthStore) APITokenByHash(ctx context.Context, hash []byte) (auth.APIToken, error) {
	row := s.DB.Read.QueryRowContext(ctx, apiTokenSelect+` WHERE token_hash=?`, hash)
	item, err := scanAPIToken(row)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.APIToken{}, auth.ErrTokenInvalid
	}
	return item, err
}
func (s AuthStore) TouchAPIToken(ctx context.Context, id string, now time.Time) error {
	_, err := s.DB.Write.ExecContext(ctx, "UPDATE api_tokens SET last_used_at_ms=? WHERE id=?", millis(now), id)
	return err
}

type scanner interface{ Scan(...any) error }

func scanAPIToken(row scanner) (auth.APIToken, error) {
	var item auth.APIToken
	var scopes, allowed string
	var enabled, reject int
	var defaultRoute sql.NullString
	var expires, last, revoked sql.NullInt64
	var created, updated int64
	err := row.Scan(&item.ID, &item.Name, &item.Prefix, &scopes, &allowed, &defaultRoute, &reject, &item.RatePerSecond, &item.Burst, &enabled, &expires, &last, &created, &updated, &revoked)
	if err != nil {
		return item, err
	}
	if err := json.Unmarshal([]byte(scopes), &item.Scopes); err != nil {
		return item, err
	}
	if err := json.Unmarshal([]byte(allowed), &item.AllowedChannelIDs); err != nil {
		return item, err
	}
	item.DefaultRouteKey, item.RejectIfNoRoute = defaultRoute.String, reject == 1
	item.Enabled = enabled == 1
	item.CreatedAt = fromMillis(created)
	item.UpdatedAt = fromMillis(updated)
	item.ExpiresAt = timePtr(expires)
	item.LastUsedAt = timePtr(last)
	item.RevokedAt = timePtr(revoked)
	return item, nil
}

const apiTokenSelect = `SELECT id,name,token_prefix,scopes_json,allowed_channel_ids_json,default_route_key,reject_if_no_route,rate_per_second,burst,enabled,expires_at_ms,last_used_at_ms,created_at_ms,updated_at_ms,revoked_at_ms FROM api_tokens`

func insertSession(ctx context.Context, tx *sql.Tx, item auth.Session) error {
	_, err := tx.ExecContext(ctx, `INSERT INTO admin_sessions(id,token_hash,user_id,csrf_token_hash,ip_address,user_agent,created_at_ms,last_seen_at_ms,expires_at_ms) VALUES(?,?,?,?,?,?,?,?,?)`, item.ID, item.TokenHash, item.UserID, item.CSRFHash, item.IPAddress, item.UserAgent, millis(item.CreatedAt), millis(item.LastSeenAt), millis(item.ExpiresAt))
	return err
}
func insertAudit(ctx context.Context, tx *sql.Tx, item auth.Audit) error {
	summary, err := json.Marshal(item.Summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?)`, item.ID, item.ActorType, nullString(item.ActorID), item.Action, item.ResourceType, nullString(item.ResourceID), nullString(item.RequestID), nullString(item.IPAddress), string(summary), millis(item.CreatedAt))
	return err
}
func millis(value time.Time) int64     { return value.UnixMilli() }
func fromMillis(value int64) time.Time { return time.UnixMilli(value) }
func nullableMillis(value *time.Time) any {
	if value == nil {
		return nil
	}
	return millis(*value)
}
func timePtr(value sql.NullInt64) *time.Time {
	if !value.Valid {
		return nil
	}
	result := fromMillis(value.Int64)
	return &result
}
func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
func nullString(value string) any {
	if value == "" {
		return nil
	}
	return value
}
