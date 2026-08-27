// Package audit writes immutable audit log entries.
package audit

import (
	"encoding/json"
	"time"

	"alert-event-router/internal/model"
)

// Logger writes audit log entries into a data store.
type Logger struct {
	store Store
}

// Store is the persistence boundary required by the audit logger.
type Store interface {
	InsertAudit(*model.AuditLog) (int64, error)
}

// NewLogger returns an audit logger backed by the given store.
func NewLogger(s Store) *Logger {
	return &Logger{store: s}
}

// Record creates an audit entry capturing a before/after snapshot.
func (l *Logger) Record(entityType string, entityID int64, action, operator, reason string, before, after any) error {
	b, err := marshalNullable(before)
	if err != nil {
		return err
	}
	a, err := marshalNullable(after)
	if err != nil {
		return err
	}
	entry := &model.AuditLog{
		EntityType: entityType,
		EntityID:   entityID,
		Action:     action,
		Operator:   operator,
		Before:     b,
		After:      a,
		Reason:     reason,
		CreatedAt:  time.Now().UTC(),
	}
	_, err = l.store.InsertAudit(entry)
	return err
}

func marshalNullable(v any) (string, error) {
	if v == nil {
		return "null", nil
	}
	out, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(out), nil
}
