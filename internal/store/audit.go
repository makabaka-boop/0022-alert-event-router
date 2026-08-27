package store

import (
	"time"

	"alert-event-router/internal/model"
)

// AuditFilter contains optional entity filters for audit log queries.
type AuditFilter struct {
	EntityType string
	EntityID   *int64
}

// InsertAudit persists an audit log entry.
func (s *Store) InsertAudit(a *model.AuditLog) (int64, error) {
	res, err := s.DB.Exec(
		`INSERT INTO audit_logs(entity_type, entity_id, action, operator, before, after, reason, created_at)
		 VALUES(?,?,?,?,?,?,?,?)`,
		a.EntityType, a.EntityID, a.Action, a.Operator, a.Before, a.After, a.Reason, a.CreatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// ListAuditByEntity returns audit entries for the given entity.
func (s *Store) ListAuditByEntity(entityType string, entityID int64) ([]model.AuditLog, error) {
	rows, err := s.DB.Query(`SELECT id, entity_type, entity_id, action, operator, before, after, reason, created_at FROM audit_logs WHERE entity_type = ? AND entity_id = ? ORDER BY id ASC`, entityType, entityID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.AuditLog
	for rows.Next() {
		var a model.AuditLog
		var createdAt string
		if err := rows.Scan(&a.ID, &a.EntityType, &a.EntityID, &a.Action, &a.Operator, &a.Before, &a.After, &a.Reason, &createdAt); err != nil {
			return nil, err
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		out = append(out, a)
	}
	return out, rows.Err()
}

// ListAudits returns a filtered, paginated page of audit logs.
func (s *Store) ListAudits(filter *AuditFilter, page, pageSize int) ([]model.AuditLog, int, error) {
	query := `SELECT id, entity_type, entity_id, action, operator, before, after, reason, created_at FROM audit_logs WHERE 1=1`
	var args []any
	if filter.EntityType != "" {
		query += ` AND entity_type = ?`
		args = append(args, filter.EntityType)
	}
	if filter.EntityID != nil {
		query += ` AND entity_id = ?`
		args = append(args, *filter.EntityID)
	}
	query += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)

	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []model.AuditLog
	for rows.Next() {
		var a model.AuditLog
		var createdAt string
		if err := rows.Scan(&a.ID, &a.EntityType, &a.EntityID, &a.Action, &a.Operator, &a.Before, &a.After, &a.Reason, &createdAt); err != nil {
			return nil, 0, err
		}
		a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		items = append(items, a)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	countQuery := `SELECT COUNT(*) FROM audit_logs WHERE 1=1`
	var countArgs []any
	if filter.EntityType != "" {
		countQuery += ` AND entity_type = ?`
		countArgs = append(countArgs, filter.EntityType)
	}
	if filter.EntityID != nil {
		countQuery += ` AND entity_id = ?`
		countArgs = append(countArgs, *filter.EntityID)
	}
	var total int
	if err := s.DB.QueryRow(countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
