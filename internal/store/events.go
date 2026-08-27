package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"alert-event-router/internal/model"
)

// ErrNotFound is returned when a requested record does not exist.
var ErrNotFound = errors.New("not found")

// InsertEvent stores a new event and returns its id.
func (s *Store) InsertEvent(e *model.Event) (int64, error) {
	tags, err := json.Marshal(e.Tags)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(
		`INSERT INTO events(event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		e.EventKey, e.Source, e.Level, e.Title, e.Message, e.OccurredAt, string(tags),
		e.RawPayload, e.Status, e.DedupCount, e.CreatedAt, e.UpdatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// FindEventByKey returns the event with the given dedup key, if any.
func (s *Store) FindEventByKey(key string) (*model.Event, error) {
	row := s.DB.QueryRow(`SELECT id, event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at FROM events WHERE event_key = ?`, key)
	return scanEvent(row)
}

// GetEvent returns the event with the given id.
func (s *Store) GetEvent(id int64) (*model.Event, error) {
	row := s.DB.QueryRow(`SELECT id, event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at FROM events WHERE id = ?`, id)
	return scanEvent(row)
}

// IncrementDedupCount bumps the dedup counter for an existing event.
func (s *Store) IncrementDedupCount(id int64) error {
	_, err := s.DB.Exec(`UPDATE events SET dedup_count = dedup_count + 1, updated_at = ? WHERE id = ?`, time.Now().UTC(), id)
	return err
}

// SetEventStatus updates an event status.
func (s *Store) SetEventStatus(id int64, status string) error {
	_, err := s.DB.Exec(`UPDATE events SET status = ?, updated_at = ? WHERE id = ?`, status, time.Now().UTC(), id)
	return err
}

// ListEventsByTimeWindow returns events whose occurred_at falls within an
// inclusive range. It is used by the statistic aggregation endpoint.
func (s *Store) ListEventsByTimeWindow(from, to int64) ([]model.Event, error) {
	rows, err := s.DB.Query(
		`SELECT id, event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at
		 FROM events WHERE occurred_at >= ? AND occurred_at <= ? ORDER BY occurred_at ASC`,
		from, to,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Event
	for rows.Next() {
		var e model.Event
		var tags, createdAt, updatedAt string
		if err := rows.Scan(&e.ID, &e.EventKey, &e.Source, &e.Level, &e.Title, &e.Message, &e.OccurredAt, &tags, &e.RawPayload, &e.Status, &e.DedupCount, &createdAt, &updatedAt); err != nil {
			return nil, err
		}
		json.Unmarshal([]byte(tags), &e.Tags)
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		out = append(out, e)
	}
	return out, rows.Err()
}

// ListEvents returns a filtered, paginated page of events.
func (s *Store) ListEvents(source, level string, from, to *int64, page, pageSize int) ([]model.Event, int, error) {
	query := `SELECT id, event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at FROM events WHERE 1=1`
	var args []any
	if source != "" {
		query += ` AND source = ?`
		args = append(args, source)
	}
	if level != "" {
		query += ` AND level = ?`
		args = append(args, level)
	}
	if from != nil {
		query += ` AND occurred_at >= ?`
		args = append(args, *from)
	}
	if to != nil {
		query += ` AND occurred_at <= ?`
		args = append(args, *to)
	}
	query += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)

	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []model.Event
	for rows.Next() {
		row := &sql.Row{}
		_ = row
		var e model.Event
		var tags string
		var createdAt, updatedAt string
		if err := rows.Scan(&e.ID, &e.EventKey, &e.Source, &e.Level, &e.Title, &e.Message, &e.OccurredAt, &tags, &e.RawPayload, &e.Status, &e.DedupCount, &createdAt, &updatedAt); err != nil {
			return nil, 0, err
		}
		json.Unmarshal([]byte(tags), &e.Tags)
		e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
		e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
		items = append(items, e)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	var total int
	countQuery := `SELECT COUNT(*) FROM events WHERE 1=1`
	var countArgs []any
	if source != "" {
		countQuery += ` AND source = ?`
		countArgs = append(countArgs, source)
	}
	if level != "" {
		countQuery += ` AND level = ?`
		countArgs = append(countArgs, level)
	}
	if from != nil {
		countQuery += ` AND occurred_at >= ?`
		countArgs = append(countArgs, *from)
	}
	if to != nil {
		countQuery += ` AND occurred_at <= ?`
		countArgs = append(countArgs, *to)
	}
	if err := s.DB.QueryRow(countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

func scanEvent(row *sql.Row) (*model.Event, error) {
	var e model.Event
	var tags string
	var createdAt, updatedAt string
	err := row.Scan(&e.ID, &e.EventKey, &e.Source, &e.Level, &e.Title, &e.Message, &e.OccurredAt, &tags, &e.RawPayload, &e.Status, &e.DedupCount, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	json.Unmarshal([]byte(tags), &e.Tags)
	e.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	e.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &e, nil
}
