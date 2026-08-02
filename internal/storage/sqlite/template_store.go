package sqlite

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/yourname/notifyrelay/internal/templates"
)

type TemplateStore struct{ DB *Database }

func (s TemplateStore) Seed(ctx context.Context, items []templates.Template) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		for _, item := range items {
			extra, err := json.Marshal(item.Draft.ExtraTemplateFields)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO message_templates(id,name,provider_type,format,subject_template,title_template,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.ProviderType, item.Draft.Format, nullString(item.Draft.SubjectTemplate), nullString(item.Draft.TitleTemplate), item.Draft.BodyTemplate, string(extra), item.Version, boolInt(item.Enabled), boolInt(item.IsBuiltin), millis(item.CreatedAt), millis(item.UpdatedAt))
			if err != nil {
				return err
			}
			if item.ID == "builtin.digest.summary" {
				_, err = tx.ExecContext(ctx, `UPDATE message_templates SET name=?,provider_type=?,format=?,subject_template=?,title_template=?,body_template=?,extra_template_json=?,version=?,enabled=1,updated_at_ms=? WHERE id=? AND is_builtin=1 AND version<?`, item.Name, item.ProviderType, item.Draft.Format, nullString(item.Draft.SubjectTemplate), nullString(item.Draft.TitleTemplate), item.Draft.BodyTemplate, string(extra), item.Version, millis(item.UpdatedAt), item.ID, item.Version)
				if err != nil {
					return err
				}
			}
		}
		return nil
	})
}
func (s TemplateStore) List(ctx context.Context) ([]templates.Template, error) {
	rows, err := s.DB.Read.QueryContext(ctx, templateSelect+` ORDER BY archived_at_ms IS NOT NULL,provider_type,name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []templates.Template{}
	for rows.Next() {
		item, scanErr := scanTemplate(rows)
		if scanErr != nil {
			return nil, scanErr
		}
		items = append(items, item)
	}
	return items, rows.Err()
}
func (s TemplateStore) Get(ctx context.Context, id string) (templates.Template, error) {
	item, err := scanTemplate(s.DB.Read.QueryRowContext(ctx, templateSelect+` WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return templates.Template{}, templates.ErrNotFound
	}
	return item, err
}
func (s TemplateStore) Create(ctx context.Context, item templates.Template, audit templates.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		if err := insertTemplate(ctx, tx, item); err != nil {
			return err
		}
		return insertTemplateAudit(ctx, tx, audit)
	})
}
func (s TemplateStore) Update(ctx context.Context, item templates.Template, audit templates.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		extra, err := json.Marshal(item.Draft.ExtraTemplateFields)
		if err != nil {
			return err
		}
		definitions, err := json.Marshal(item.Draft.VariableDefinitions)
		if err != nil {
			return err
		}
		result, err := tx.ExecContext(ctx, `UPDATE message_templates SET name=?,provider_type=?,format=?,subject_template=?,title_template=?,body_template=?,extra_template_json=?,variable_definitions_json=?,version=?,enabled=?,updated_at_ms=? WHERE id=? AND version=? AND is_builtin=0 AND archived_at_ms IS NULL`, item.Name, item.ProviderType, item.Draft.Format, nullString(item.Draft.SubjectTemplate), nullString(item.Draft.TitleTemplate), item.Draft.BodyTemplate, string(extra), string(definitions), item.Version, boolInt(item.Enabled), millis(item.UpdatedAt), item.ID, item.Version-1)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			var exists int
			if scanErr := tx.QueryRowContext(ctx, `SELECT count(*) FROM message_templates WHERE id=?`, item.ID).Scan(&exists); scanErr != nil {
				return scanErr
			}
			if exists == 1 {
				return templates.ErrVersionConflict
			}
			return templates.ErrNotFound
		}
		return insertTemplateAudit(ctx, tx, audit)
	})
}
func (s TemplateStore) Archive(ctx context.Context, id string, now time.Time, audit templates.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		result, err := tx.ExecContext(ctx, `UPDATE message_templates SET enabled=0,archived_at_ms=?,updated_at_ms=? WHERE id=? AND is_builtin=0 AND archived_at_ms IS NULL`, millis(now), millis(now), id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return templates.ErrNotFound
		}
		return insertTemplateAudit(ctx, tx, audit)
	})
}
func (s TemplateStore) Delete(ctx context.Context, id string, audit templates.Audit) error {
	return WithTx(ctx, s.DB.Write, func(tx *sql.Tx) error {
		var references int
		if err := tx.QueryRowContext(ctx, `SELECT
			(SELECT count(*) FROM routing_rule_targets WHERE template_id=?) +
			(SELECT count(*) FROM digest_buckets WHERE template_id=?) +
			(SELECT count(*) FROM deliveries WHERE template_id=?)`, id, id, id).Scan(&references); err != nil {
			return err
		}
		if references > 0 {
			return templates.ErrReferenced
		}
		result, err := tx.ExecContext(ctx, `DELETE FROM message_templates WHERE id=? AND is_builtin=0 AND archived_at_ms IS NOT NULL`, id)
		if err != nil {
			return err
		}
		affected, _ := result.RowsAffected()
		if affected == 0 {
			return templates.ErrNotFound
		}
		return insertTemplateAudit(ctx, tx, audit)
	})
}
func (s TemplateStore) ReferenceCounts(ctx context.Context, ids []string) (map[string]int, error) {
	result := map[string]int{}
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, len(ids))
	for i, id := range ids {
		args[i] = id
	}
	rows, err := s.DB.Read.QueryContext(ctx, `SELECT template_id,count(*) FROM routing_rule_targets WHERE template_id IN (`+placeholders+`) GROUP BY template_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		result[id] = count
	}
	return result, rows.Err()
}
func (s TemplateStore) DeletionReferenceCounts(ctx context.Context, ids []string) (map[string]int, error) {
	result := map[string]int{}
	if len(ids) == 0 {
		return result, nil
	}
	placeholders := strings.TrimSuffix(strings.Repeat("?,", len(ids)), ",")
	args := make([]any, 0, len(ids)*3)
	for range 3 {
		for _, id := range ids {
			args = append(args, id)
		}
	}
	query := `SELECT template_id,sum(amount) FROM (
		SELECT template_id,count(*) amount FROM routing_rule_targets WHERE template_id IN (` + placeholders + `) GROUP BY template_id
		UNION ALL SELECT template_id,count(*) FROM digest_buckets WHERE template_id IN (` + placeholders + `) GROUP BY template_id
		UNION ALL SELECT template_id,count(*) FROM deliveries WHERE template_id IN (` + placeholders + `) GROUP BY template_id
	) GROUP BY template_id`
	rows, err := s.DB.Read.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var count int
		if err := rows.Scan(&id, &count); err != nil {
			return nil, err
		}
		result[id] = count
	}
	return result, rows.Err()
}

const templateSelect = `SELECT id,name,provider_type,format,subject_template,title_template,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms,archived_at_ms,variable_definitions_json FROM message_templates`

func scanTemplate(row scanner) (templates.Template, error) {
	var item templates.Template
	var subject, title sql.NullString
	var extra, definitions string
	var enabled, builtin int
	var created, updated int64
	var archived sql.NullInt64
	err := row.Scan(&item.ID, &item.Name, &item.ProviderType, &item.Draft.Format, &subject, &title, &item.Draft.BodyTemplate, &extra, &item.Version, &enabled, &builtin, &created, &updated, &archived, &definitions)
	if err != nil {
		return item, err
	}
	item.Draft.SubjectTemplate = subject.String
	item.Draft.TitleTemplate = title.String
	if err = json.Unmarshal([]byte(extra), &item.Draft.ExtraTemplateFields); err != nil {
		return item, err
	}
	if err = json.Unmarshal([]byte(definitions), &item.Draft.VariableDefinitions); err != nil {
		return item, err
	}
	item.Enabled = enabled == 1
	item.IsBuiltin = builtin == 1
	item.CreatedAt = fromMillis(created)
	item.UpdatedAt = fromMillis(updated)
	item.ArchivedAt = timePtr(archived)
	return item, nil
}
func insertTemplate(ctx context.Context, tx *sql.Tx, item templates.Template) error {
	extra, err := json.Marshal(item.Draft.ExtraTemplateFields)
	if err != nil {
		return err
	}
	definitions, err := json.Marshal(item.Draft.VariableDefinitions)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO message_templates(id,name,provider_type,format,subject_template,title_template,body_template,extra_template_json,version,enabled,is_builtin,created_at_ms,updated_at_ms,archived_at_ms,variable_definitions_json) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, item.ID, item.Name, item.ProviderType, item.Draft.Format, nullString(item.Draft.SubjectTemplate), nullString(item.Draft.TitleTemplate), item.Draft.BodyTemplate, string(extra), item.Version, boolInt(item.Enabled), boolInt(item.IsBuiltin), millis(item.CreatedAt), millis(item.UpdatedAt), nullableMillis(item.ArchivedAt), string(definitions))
	return err
}
func insertTemplateAudit(ctx context.Context, tx *sql.Tx, item templates.Audit) error {
	summary, err := json.Marshal(item.Summary)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO audit_logs(id,actor_type,actor_id,action,resource_type,resource_id,request_id,ip_address,summary_json,created_at_ms) VALUES(?,'admin',?,?,'template',?,?,?,?,?)`, item.ID, nullString(item.ActorID), item.Action, nullString(item.ResourceID), nullString(item.RequestID), nullString(item.IPAddress), string(summary), millis(item.CreatedAt))
	return err
}
