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
	entry model.AuditLog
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
	entry, err := newEntry(entityType, entityID, action, operator, reason, before, after)
	if err != nil {
		return err
	}
	_, err = l.store.InsertAudit(&entry)
	return err
}

// RecordAsync creates an audit entry and reports the persistence result asynchronously.
func (l *Logger) RecordAsync(entityType string, entityID int64, action, operator, reason string, before, after any) <-chan error {
	result := make(chan error, 1)
	entry, err := newEntry(entityType, entityID, action, operator, reason, before, after)
	if err != nil {
		result <- err
		close(result)
		return result
	}
	l.entry = entry
	go func() {
		_, err := l.store.InsertAudit(&l.entry)
		result <- err
		close(result)
	}()
	return result
}

func newEntry(entityType string, entityID int64, action, operator, reason string, before, after any) (model.AuditLog, error) {
	b, err := marshalNullable(before)
	if err != nil {
		return model.AuditLog{}, err
	}
	a, err := marshalNullable(after)
	if err != nil {
		return model.AuditLog{}, err
	}
	entry := model.AuditLog{
		EntityType: entityType,
		EntityID:   entityID,
		Action:     action,
		Operator:   operator,
		Before:     b,
		After:      a,
		Reason:     reason,
		CreatedAt:  time.Now().UTC(),
	}
	return entry, nil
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
