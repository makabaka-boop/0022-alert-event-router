package store

import (
	"time"

	"alert-event-router/internal/model"
)

type AuditStream struct {
	Entries chan model.AuditLog
	Done    <-chan error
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
	stream, err := s.StreamAuditByEntity(entityType, entityID)
	if err != nil {
		return nil, err
	}

	var out []model.AuditLog
	for {
		select {
		case a := <-stream.Entries:
			out = append(out, a)
		case err := <-stream.Done:
			return out, err
		}
	}
}

func (s *Store) StreamAuditByEntity(entityType string, entityID int64) (*AuditStream, error) {
	rows, err := s.DB.Query(`SELECT id, entity_type, entity_id, action, operator, before, after, reason, created_at FROM audit_logs WHERE entity_type = ? AND entity_id = ? ORDER BY id ASC`, entityType, entityID)
	if err != nil {
		return nil, err
	}

	entries := make(chan model.AuditLog)
	done := make(chan error, 1)
	go func() {
		defer rows.Close()
		for rows.Next() {
			var a model.AuditLog
			var createdAt string
			if err := rows.Scan(&a.ID, &a.EntityType, &a.EntityID, &a.Action, &a.Operator, &a.Before, &a.After, &a.Reason, &createdAt); err != nil {
				done <- err
				return
			}
			a.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
			entries <- a
		}
		done <- rows.Err()
	}()

	return &AuditStream{Entries: entries, Done: done}, nil
}

// ListAudits returns a filtered, paginated page of audit logs. entityType and
// entityID are optional filters.
func (s *Store) ListAudits(entityType string, entityID *int64, page, pageSize int) ([]model.AuditLog, int, error) {
	query := `SELECT id, entity_type, entity_id, action, operator, before, after, reason, created_at FROM audit_logs WHERE 1=1`
	var args []any
	if entityType != "" {
		query += ` AND entity_type = ?`
		args = append(args, entityType)
	}
	if entityID != nil {
		query += ` AND entity_id = ?`
		args = append(args, *entityID)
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
	if entityType != "" {
		countQuery += ` AND entity_type = ?`
		countArgs = append(countArgs, entityType)
	}
	if entityID != nil {
		countQuery += ` AND entity_id = ?`
		countArgs = append(countArgs, *entityID)
	}
	var total int
	if err := s.DB.QueryRow(countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}
