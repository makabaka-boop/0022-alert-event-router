package store

import (
	"database/sql"
	"errors"
	"time"

	"alert-event-router/internal/delivery"
	"alert-event-router/internal/model"
)

// InsertDelivery persists a new delivery record.
func (s *Store) InsertDelivery(d *model.Delivery) (int64, error) {
	var nextRetry, sentAt *string
	if d.NextRetryAt != nil {
		v := d.NextRetryAt.Format(time.RFC3339Nano)
		nextRetry = &v
	}
	if d.SentAt != nil {
		v := d.SentAt.Format(time.RFC3339Nano)
		sentAt = &v
	}
	res, err := s.DB.Exec(
		`INSERT INTO deliveries(event_id, route_id, channel, target, status, attempts, last_error, next_retry_at, sent_at, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		d.EventID, d.RouteID, d.Channel, d.Target, d.Status, d.Attempts, d.LastError, nextRetry, sentAt, d.CreatedAt, d.UpdatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetDelivery returns the delivery with the given id.
func (s *Store) GetDelivery(id int64) (*model.Delivery, error) {
	row := s.DB.QueryRow(`SELECT id, event_id, route_id, channel, target, status, attempts, last_error, next_retry_at, sent_at, created_at, updated_at FROM deliveries WHERE id = ?`, id)
	return scanDelivery(row)
}

// ListDeliveriesByEvent returns deliveries associated with an event.
func (s *Store) ListDeliveriesByEvent(eventID int64) ([]model.Delivery, error) {
	rows, err := s.DB.Query(`SELECT id, event_id, route_id, channel, target, status, attempts, last_error, next_retry_at, sent_at, created_at, updated_at FROM deliveries WHERE event_id = ? ORDER BY id ASC`, eventID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Delivery
	for rows.Next() {
		d, err := scanDeliveryRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// ListDeliveries returns a filtered, paginated page of deliveries.
func (s *Store) ListDeliveries(eventID *int64, channel, status string, page, pageSize int) ([]model.Delivery, int, error) {
	query := `SELECT id, event_id, route_id, channel, target, status, attempts, last_error, next_retry_at, sent_at, created_at, updated_at FROM deliveries WHERE 1=1`
	var args []any
	if eventID != nil {
		query += ` AND event_id = ?`
		args = append(args, *eventID)
	}
	if channel != "" {
		query += ` AND channel = ?`
		args = append(args, channel)
	}
	if status != "" {
		query += ` AND status = ?`
		args = append(args, status)
	}
	query += ` ORDER BY id DESC LIMIT ? OFFSET ?`
	args = append(args, pageSize, (page-1)*pageSize)

	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	var items []model.Delivery
	for rows.Next() {
		d, err := scanDeliveryRows(rows)
		if err != nil {
			return nil, 0, err
		}
		items = append(items, *d)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}

	var total int
	countQuery := `SELECT COUNT(*) FROM deliveries WHERE 1=1`
	var countArgs []any
	if eventID != nil {
		countQuery += ` AND event_id = ?`
		countArgs = append(countArgs, *eventID)
	}
	if channel != "" {
		countQuery += ` AND channel = ?`
		countArgs = append(countArgs, channel)
	}
	if status != "" {
		countQuery += ` AND status = ?`
		countArgs = append(countArgs, status)
	}
	if err := s.DB.QueryRow(countQuery, countArgs...).Scan(&total); err != nil {
		return nil, 0, err
	}
	return items, total, nil
}

// ListRetryableDeliveries returns deliveries due for retry: any FAILED
// delivery (the worker caps them by maximum attempts) plus RETRYING ones whose
// next_retry_at has expired.
func (s *Store) ListRetryableDeliveries(now time.Time, limit int) ([]model.Delivery, error) {
	rows, err := s.DB.Query(
		`SELECT id, event_id, route_id, channel, target, status, attempts, last_error, next_retry_at, sent_at, created_at, updated_at
		 FROM deliveries
		 WHERE status = ? OR (status = ? AND (next_retry_at IS NULL OR next_retry_at <= ?))
		 ORDER BY id ASC LIMIT ?`,
		model.DeliveryFailed, model.DeliveryRetrying, now.Format(time.RFC3339Nano), limit,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.Delivery
	for rows.Next() {
		d, err := scanDeliveryRows(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *d)
	}
	return out, rows.Err()
}

// MarkRetryAttempt records the outcome of a retry attempt, updating attempts,
// status, error and the next retry schedule.
func (s *Store) MarkRetryAttempt(id int64, attempts int, status, lastError string, nextRetry, sentAt *time.Time) error {
	var nextRetryStr, sentAtStr *string
	if nextRetry != nil {
		v := nextRetry.Format(time.RFC3339Nano)
		nextRetryStr = &v
	}
	if sentAt != nil {
		v := sentAt.Format(time.RFC3339Nano)
		sentAtStr = &v
	}
	_, err := s.DB.Exec(
		`UPDATE deliveries SET attempts = ?, status = ?, last_error = ?, next_retry_at = ?, sent_at = ?, updated_at = ? WHERE id = ?`,
		attempts, status, lastError, nextRetryStr, sentAtStr, time.Now().UTC(), id,
	)
	return err
}

// ResetDeliveryForRetry resets a delivery into RETRYING with a next_retry_at.
func (s *Store) ResetDeliveryForRetry(id int64, attempts int, nextRetry time.Time) error {
	v := nextRetry.Format(time.RFC3339Nano)
	_, err := s.DB.Exec(
		`UPDATE deliveries SET status = ?, attempts = ?, next_retry_at = ?, updated_at = ? WHERE id = ?`,
		model.DeliveryRetrying, attempts, v, time.Now().UTC(), id,
	)
	return err
}

// EscalateChannel switches a delivery to a fallback channel, resetting its
// target from the sender config is the caller's responsibility.
func (s *Store) EscalateChannel(id int64, channel string) error {
	_, err := s.DB.Exec(
		`UPDATE deliveries SET channel = ?, updated_at = ? WHERE id = ?`,
		channel, time.Now().UTC(), id,
	)
	return err
}

// UpdateDeliveryResult applies a send result to a delivery record.
func (s *Store) UpdateDeliveryResult(id int64, res delivery.Result) error {
	status := model.DeliverySuccess
	if !res.Success {
		status = model.DeliveryFailed
	}
	now := time.Now().UTC()
	var sentAt *string
	if res.Success {
		v := now.Format(time.RFC3339Nano)
		sentAt = &v
	}
	args := []any{status, res.Error, sentAt, now, id}
	_, err := s.DB.Exec(`UPDATE deliveries SET status = ?, last_error = ?, sent_at = ?, updated_at = ? WHERE id = ?`, args...)
	return err
}

func scanDelivery(row *sql.Row) (*model.Delivery, error) {
	var d model.Delivery
	var nextRetry, sentAt sql.NullString
	var createdAt, updatedAt string
	err := row.Scan(&d.ID, &d.EventID, &d.RouteID, &d.Channel, &d.Target, &d.Status, &d.Attempts, &d.LastError, &nextRetry, &sentAt, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	d.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	d.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	if nextRetry.Valid {
		t, _ := time.Parse(time.RFC3339Nano, nextRetry.String)
		d.NextRetryAt = &t
	}
	if sentAt.Valid {
		t, _ := time.Parse(time.RFC3339Nano, sentAt.String)
		d.SentAt = &t
	}
	return &d, nil
}

func scanDeliveryRows(rows *sql.Rows) (*model.Delivery, error) {
	var d model.Delivery
	var nextRetry, sentAt sql.NullString
	var createdAt, updatedAt string
	err := rows.Scan(&d.ID, &d.EventID, &d.RouteID, &d.Channel, &d.Target, &d.Status, &d.Attempts, &d.LastError, &nextRetry, &sentAt, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	d.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	d.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	if nextRetry.Valid {
		t, _ := time.Parse(time.RFC3339Nano, nextRetry.String)
		d.NextRetryAt = &t
	}
	if sentAt.Valid {
		t, _ := time.Parse(time.RFC3339Nano, sentAt.String)
		d.SentAt = &t
	}
	return &d, nil
}
