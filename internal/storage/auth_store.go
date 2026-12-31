package storage

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/luoye663/NotifyRelay/internal/auth"
)

type AuthStore struct{ DB *Database }

func (s AuthStore) AdminCount(ctx context.Context) (int, error) {
	var count int
	err := s.DB.Read.QueryRowContext(ctx, "SELECT count(*) FROM admin_users").Scan(&count)
	return count, err
}

func (s AuthStore) Setup(ctx context.Context, user auth.User, session auth.Session, vault *auth.TokenVault, audit auth.Audit) error {
	return s.DB.scopedTx(ctx, setupScope, func(tx *sql.Tx) error {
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
		if vault != nil {
			if err := upsertTokenVaultTx(ctx, tx, *vault); err != nil {
				return err
			}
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
	err := s.DB.Read.QueryRowContext(ctx, `SELECT id,username,password_hash,enabled,failed_login_count,locked_until_ms,created_at_ms FROM admin_users WHERE lower(username)=lower(?)`, username).Scan(&user.ID, &user.Username, &user.PasswordHash, &enabled, &user.FailedLoginCount, &locked, &created)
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

// 节点重连和主服务重启都会重新上报末次更新结果，以实例和任务去重。
func (s AuthStore) RecordUpdateResult(ctx context.Context, instance, task, version, stage string) error {
	if task == "" || len(task) > 128 || len(version) > 64 || (stage != "success" && stage != "rolled_back" && stage != "failed") {
		return nil
	}
	id := fmt.Sprintf("update-%x", sha256.Sum256([]byte(instance+"\x00"+task+"\x00"+stage)))
	summary, _ := json.Marshal(map[string]string{"task": task, "version": version})
	_, err := s.DB.Write.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,action,resource_type,resource_id,summary_json,created_at_ms)
 VALUES(?,'system',?,'instance',?,?,?) ON CONFLICT(id) DO NOTHING`, id, "update."+stage, instance, string(summary), time.Now().UnixMilli())
	return err
}

func (s AuthStore) LoginSuccess(ctx context.Context, userID string, session auth.Session, vault *auth.TokenVault, audit auth.Audit, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE admin_users SET failed_login_count=0,locked_until_ms=NULL,last_login_at_ms=?,updated_at_ms=? WHERE id=?`, millis(now), millis(now), userID); err != nil {
			return err
		}
		if vault != nil {
			if err := upsertTokenVaultTx(ctx, tx, *vault); err != nil {
				return err
			}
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

func (s AuthStore) ChangePassword(ctx context.Context, userID, currentID, passwordHash string, csrfHash []byte, vault *auth.TokenVault, audit auth.Audit, now time.Time) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "UPDATE admin_users SET password_hash=?,updated_at_ms=? WHERE id=?", passwordHash, millis(now), userID); err != nil {
			return err
		}
		if vault != nil {
			if err := upsertTokenVaultTx(ctx, tx, *vault); err != nil {
				return err
			}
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

func (s AuthStore) TokenVaultByUserID(ctx context.Context, userID string) (auth.TokenVault, error) {
	var item auth.TokenVault
	var created, updated int64
	err := s.DB.Read.QueryRowContext(ctx, `SELECT user_id,cipher_version,public_key,encrypted_private_key,nonce,kdf_salt,kdf_params,created_at_ms,updated_at_ms FROM admin_token_vaults WHERE user_id=?`, userID).
		Scan(&item.UserID, &item.CipherVersion, &item.PublicKey, &item.EncryptedPrivateKey, &item.Nonce, &item.KDFSalt, &item.KDFParams, &created, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.TokenVault{}, auth.ErrNotFound
	}
	if err != nil {
		return auth.TokenVault{}, err
	}
	item.CreatedAt = fromMillis(created)
	item.UpdatedAt = fromMillis(updated)
	return item, nil
}

func (s AuthStore) UpsertTokenVault(ctx context.Context, vault auth.TokenVault) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		return upsertTokenVaultTx(ctx, tx, vault)
	})
}

func (s AuthStore) ListAPITokens(ctx context.Context) ([]auth.APIToken, error) {
	rows, err := s.DB.Read.QueryContext(ctx, apiTokenSelect+` ORDER BY t.created_at_ms DESC`)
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

const tokenAuthSelect = `SELECT id,name,token_hash,scopes_json,allowed_channel_ids_json,
	coalesce(default_route_key,''),reject_if_no_route,rate_per_second,burst,enabled,expires_at_ms
	FROM api_tokens WHERE revoked_at_ms IS NULL`

func scanTokenAuth(row scanner) (auth.APIToken, error) {
	var item auth.APIToken
	var scopes, allowed []byte
	var expires sql.NullInt64
	if err := row.Scan(&item.ID, &item.Name, &item.Hash, &scopes, &allowed, &item.DefaultRouteKey,
		&item.RejectIfNoRoute, &item.RatePerSecond, &item.Burst, &item.Enabled, &expires); err != nil {
		return auth.APIToken{}, err
	}
	if len(item.Hash) != sha256.Size {
		return auth.APIToken{}, fmt.Errorf("invalid hash length for API token %s", item.ID)
	}
	if err := json.Unmarshal(scopes, &item.Scopes); err != nil {
		return auth.APIToken{}, fmt.Errorf("decode scopes for API token %s: %w", item.ID, err)
	}
	if err := json.Unmarshal(allowed, &item.AllowedChannelIDs); err != nil {
		return auth.APIToken{}, fmt.Errorf("decode allowed channels for API token %s: %w", item.ID, err)
	}
	item.ExpiresAt = timePtr(expires)
	return item, nil
}

func (s AuthStore) LoadEnabledAPITokens(ctx context.Context) ([]auth.APIToken, error) {
	rows, err := s.DB.Read.QueryContext(ctx, tokenAuthSelect+` AND enabled=1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []auth.APIToken
	for rows.Next() {
		item, err := scanTokenAuth(rows)
		if err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

// 编辑请求不含哈希，轮换请求不含权限。事务内读取完整鉴权数据，读取失败时连同变更和审计一起回滚。
func (s AuthStore) writeAPIToken(ctx context.Context, id string, audit auth.Audit, write func(*sql.Tx) error) (auth.APIToken, error) {
	var saved auth.APIToken
	err := WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if err := write(tx); err != nil {
			return err
		}
		if err := insertAudit(ctx, tx, audit); err != nil {
			return err
		}
		var err error
		saved, err = scanTokenAuth(tx.QueryRowContext(ctx, tokenAuthSelect+` AND id=?`, id))
		return err
	})
	return saved, err
}

func (s AuthStore) CreateAPIToken(ctx context.Context, item auth.APIToken, secret *auth.APITokenSecret, audit auth.Audit) (auth.APIToken, error) {
	return s.writeAPIToken(ctx, item.ID, audit, func(tx *sql.Tx) error {
		if err := validateAllowedChannels(ctx, tx, item.AllowedChannelIDs); err != nil {
			return err
		}
		scopes, _ := json.Marshal(item.Scopes)
		allowed, _ := json.Marshal(item.AllowedChannelIDs)
		if _, err := tx.ExecContext(ctx, `INSERT INTO api_tokens(id,name,token_prefix,token_hash,enabled,scopes_json,allowed_channel_ids_json,default_route_key,reject_if_no_route,rate_per_second,burst,expires_at_ms,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.Prefix, item.Hash, boolInt(item.Enabled), string(scopes), string(allowed), nullString(item.DefaultRouteKey), boolInt(item.RejectIfNoRoute), item.RatePerSecond, item.Burst, nullableMillis(item.ExpiresAt), millis(item.CreatedAt), millis(item.UpdatedAt)); err != nil {
			return err
		}
		if secret != nil {
			return upsertAPITokenSecretTx(ctx, tx, *secret)
		}
		return nil
	})
}

func (s AuthStore) UpdateAPIToken(ctx context.Context, item auth.APIToken, audit auth.Audit) (auth.APIToken, error) {
	return s.writeAPIToken(ctx, item.ID, audit, func(tx *sql.Tx) error {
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
		return nil
	})
}
func validateAllowedChannels(ctx context.Context, tx *sql.Tx, ids []string) error {
	for _, id := range ids {
		var archived sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT archived_at_ms FROM channels WHERE id=?`, id).Scan(&archived); errors.Is(err, sql.ErrNoRows) {
			return auth.ErrAllowedChannels
		} else if err != nil {
			return err
		} else if archived.Valid {
			return auth.ErrAllowedChannels
		}
	}
	return nil
}
func (s AuthStore) RotateAPIToken(ctx context.Context, item auth.APIToken, secret *auth.APITokenSecret, audit auth.Audit) (auth.APIToken, error) {
	return s.writeAPIToken(ctx, item.ID, audit, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE api_tokens SET token_prefix=?,token_hash=?,last_used_at_ms=NULL,updated_at_ms=? WHERE id=? AND revoked_at_ms IS NULL`, item.Prefix, item.Hash, millis(item.UpdatedAt), item.ID)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return auth.ErrNotFound
		}
		if secret != nil {
			return upsertAPITokenSecretTx(ctx, tx, *secret)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM api_token_secrets WHERE token_id=?`, item.ID)
		return err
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
		if _, err := tx.ExecContext(ctx, `DELETE FROM api_token_secrets WHERE token_id=?`, id); err != nil {
			return err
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
func (s AuthStore) APITokenSecretByID(ctx context.Context, id string) (auth.APIToken, *auth.APITokenSecret, error) {
	var item auth.APIToken
	var scopes, allowed string
	var enabled, reject, revealable int
	var defaultRoute sql.NullString
	var expires, last, revoked sql.NullInt64
	var created, updated int64
	var cipherVersion sql.NullInt64
	var ephemeralPub, nonce, ciphertext []byte
	var secretUpdated sql.NullInt64

	err := s.DB.Read.QueryRowContext(ctx, `
		SELECT t.id,t.name,t.token_prefix,t.token_hash,t.scopes_json,t.allowed_channel_ids_json,t.default_route_key,t.reject_if_no_route,t.rate_per_second,t.burst,t.enabled,
		       CASE WHEN s.token_id IS NOT NULL AND t.revoked_at_ms IS NULL THEN 1 ELSE 0 END,
		       t.expires_at_ms,t.last_used_at_ms,t.created_at_ms,t.updated_at_ms,t.revoked_at_ms,
		       s.cipher_version,s.ephemeral_public_key,s.nonce,s.ciphertext,s.updated_at_ms
		FROM api_tokens t
		LEFT JOIN api_token_secrets s ON s.token_id=t.id
		WHERE t.id=?`, id).
		Scan(&item.ID, &item.Name, &item.Prefix, &item.Hash, &scopes, &allowed, &defaultRoute, &reject, &item.RatePerSecond, &item.Burst, &enabled, &revealable, &expires, &last, &created, &updated, &revoked, &cipherVersion, &ephemeralPub, &nonce, &ciphertext, &secretUpdated)
	if errors.Is(err, sql.ErrNoRows) {
		return auth.APIToken{}, nil, auth.ErrNotFound
	}
	if err != nil {
		return auth.APIToken{}, nil, err
	}
	if err := json.Unmarshal([]byte(scopes), &item.Scopes); err != nil {
		return auth.APIToken{}, nil, err
	}
	if err := json.Unmarshal([]byte(allowed), &item.AllowedChannelIDs); err != nil {
		return auth.APIToken{}, nil, err
	}
	item.DefaultRouteKey, item.RejectIfNoRoute = defaultRoute.String, reject == 1
	item.Enabled = enabled == 1
	item.Revealable = revealable == 1
	item.CreatedAt = fromMillis(created)
	item.UpdatedAt = fromMillis(updated)
	item.ExpiresAt = timePtr(expires)
	item.LastUsedAt = timePtr(last)
	item.RevokedAt = timePtr(revoked)
	if !cipherVersion.Valid {
		return item, nil, nil
	}
	secret := &auth.APITokenSecret{
		TokenID:            item.ID,
		CipherVersion:      int(cipherVersion.Int64),
		EphemeralPublicKey: ephemeralPub,
		Nonce:              nonce,
		Ciphertext:         ciphertext,
		UpdatedAt:          fromMillis(secretUpdated.Int64),
	}
	return item, secret, nil
}
func (s AuthStore) TouchAPIToken(ctx context.Context, id string, now time.Time) error {
	_, err := s.DB.Write.ExecContext(ctx, "UPDATE api_tokens SET last_used_at_ms=? WHERE id=?", millis(now), id)
	return err
}

type scanner interface{ Scan(...any) error }

func scanAPIToken(row scanner) (auth.APIToken, error) {
	var item auth.APIToken
	var scopes, allowed string
	var enabled, reject, revealable int
	var defaultRoute sql.NullString
	var expires, last, revoked sql.NullInt64
	var created, updated int64
	err := row.Scan(&item.ID, &item.Name, &item.Prefix, &scopes, &allowed, &defaultRoute, &reject, &item.RatePerSecond, &item.Burst, &enabled, &revealable, &expires, &last, &created, &updated, &revoked)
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
	item.Revealable = revealable == 1
	item.CreatedAt = fromMillis(created)
	item.UpdatedAt = fromMillis(updated)
	item.ExpiresAt = timePtr(expires)
	item.LastUsedAt = timePtr(last)
	item.RevokedAt = timePtr(revoked)
	return item, nil
}

const apiTokenSelect = `SELECT t.id,t.name,t.token_prefix,t.scopes_json,t.allowed_channel_ids_json,t.default_route_key,t.reject_if_no_route,t.rate_per_second,t.burst,t.enabled,CASE WHEN s.token_id IS NOT NULL AND t.revoked_at_ms IS NULL THEN 1 ELSE 0 END,t.expires_at_ms,t.last_used_at_ms,t.created_at_ms,t.updated_at_ms,t.revoked_at_ms FROM api_tokens t LEFT JOIN api_token_secrets s ON s.token_id=t.id`

func upsertTokenVaultTx(ctx context.Context, tx *sql.Tx, vault auth.TokenVault) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO admin_token_vaults(user_id,cipher_version,public_key,encrypted_private_key,nonce,kdf_salt,kdf_params,created_at_ms,updated_at_ms)
		VALUES(?,?,?,?,?,?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET
			cipher_version=excluded.cipher_version,
			public_key=excluded.public_key,
			encrypted_private_key=excluded.encrypted_private_key,
			nonce=excluded.nonce,
			kdf_salt=excluded.kdf_salt,
			kdf_params=excluded.kdf_params,
			updated_at_ms=excluded.updated_at_ms`,
		vault.UserID, vault.CipherVersion, vault.PublicKey, vault.EncryptedPrivateKey, vault.Nonce, vault.KDFSalt, vault.KDFParams, millis(vault.CreatedAt), millis(vault.UpdatedAt))
	return err
}

func upsertAPITokenSecretTx(ctx context.Context, tx *sql.Tx, secret auth.APITokenSecret) error {
	_, err := tx.ExecContext(ctx, `
		INSERT INTO api_token_secrets(token_id,cipher_version,ephemeral_public_key,nonce,ciphertext,updated_at_ms)
		VALUES(?,?,?,?,?,?)
		ON CONFLICT(token_id) DO UPDATE SET
			cipher_version=excluded.cipher_version,
			ephemeral_public_key=excluded.ephemeral_public_key,
			nonce=excluded.nonce,
			ciphertext=excluded.ciphertext,
			updated_at_ms=excluded.updated_at_ms`,
		secret.TokenID, secret.CipherVersion, secret.EphemeralPublicKey, secret.Nonce, secret.Ciphertext, millis(secret.UpdatedAt))
	return err
}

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
