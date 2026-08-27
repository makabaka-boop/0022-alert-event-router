package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"time"

	"alert-event-router/internal/model"
)

// InsertRoute persists a new route.
func (s *Store) InsertRoute(r *model.Route) (int64, error) {
	levels, err := json.Marshal(r.LevelMatch)
	if err != nil {
		return 0, err
	}
	tags, err := json.Marshal(r.TagMatch)
	if err != nil {
		return 0, err
	}
	channels, err := json.Marshal(r.Channels)
	if err != nil {
		return 0, err
	}
	res, err := s.DB.Exec(
		`INSERT INTO routes(name, priority, enabled, source_match, level_match, tag_match, channels, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?)`,
		r.Name, r.Priority, boolToInt(r.Enabled), r.SourceMatch, string(levels), string(tags), string(channels), r.CreatedAt, r.UpdatedAt,
	)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// GetRoute returns the route with the given id.
func (s *Store) GetRoute(id int64) (*model.Route, error) {
	row := s.DB.QueryRow(`SELECT id, name, priority, enabled, source_match, level_match, tag_match, channels, created_at, updated_at FROM routes WHERE id = ?`, id)
	return scanRoute(row)
}

// ListRoutes returns all routes, optionally filtered by enabled status.
func (s *Store) ListRoutes(enabled *bool) ([]model.Route, error) {
	query := `SELECT id, name, priority, enabled, source_match, level_match, tag_match, channels, created_at, updated_at FROM routes`
	var args []any
	if enabled != nil {
		query += ` WHERE enabled = ?`
		args = append(args, boolToInt(*enabled))
	}
	query += ` ORDER BY priority DESC, id ASC`
	rows, err := s.DB.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var routes []model.Route
	for rows.Next() {
		r, err := scanRouteRows(rows)
		if err != nil {
			return nil, err
		}
		routes = append(routes, *r)
	}
	return routes, rows.Err()
}

// FindRouteByName returns a route by its unique name, if present.
func (s *Store) FindRouteByName(name string) (*model.Route, error) {
	row := s.DB.QueryRow(`SELECT id, name, priority, enabled, source_match, level_match, tag_match, channels, created_at, updated_at FROM routes WHERE name = ?`, name)
	return scanRoute(row)
}

// ListEnabledRoutes returns all enabled routes ordered by priority.
func (s *Store) ListEnabledRoutes() ([]model.Route, error) {
	enabled := true
	return s.ListRoutes(&enabled)
}

// RouteHasDeliveries reports whether a route is referenced by any delivery.
func (s *Store) RouteHasDeliveries(routeID int64) (bool, error) {
	var n int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM deliveries WHERE route_id = ?`, routeID).Scan(&n)
	if err != nil {
		return false, err
	}
	return n > 0, nil
}

// SetRouteEnabled toggles the enabled flag of a route.
func (s *Store) SetRouteEnabled(id int64, enabled bool) error {
	_, err := s.DB.Exec(`UPDATE routes SET enabled = ?, updated_at = ? WHERE id = ?`, boolToInt(enabled), time.Now().UTC(), id)
	return err
}

// UpdateRoute persists changes to an existing route's mutable fields.
func (s *Store) UpdateRoute(r *model.Route) error {
	levels, err := json.Marshal(r.LevelMatch)
	if err != nil {
		return err
	}
	tags, err := json.Marshal(r.TagMatch)
	if err != nil {
		return err
	}
	channels, err := json.Marshal(r.Channels)
	if err != nil {
		return err
	}
	_, err = s.DB.Exec(
		`UPDATE routes SET name = ?, priority = ?, enabled = ?, source_match = ?, level_match = ?, tag_match = ?, channels = ?, updated_at = ? WHERE id = ?`,
		r.Name, r.Priority, boolToInt(r.Enabled), r.SourceMatch, string(levels), string(tags), string(channels), time.Now().UTC(), r.ID,
	)
	return err
}

// DeleteRoute physically deletes a route that has no associated deliveries.
func (s *Store) DeleteRoute(id int64) error {
	res, err := s.DB.Exec(`DELETE FROM routes WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func scanRoute(row *sql.Row) (*model.Route, error) {
	var r model.Route
	var enabled int
	var levels, tags, channels string
	var createdAt, updatedAt string
	err := row.Scan(&r.ID, &r.Name, &r.Priority, &enabled, &r.SourceMatch, &levels, &tags, &channels, &createdAt, &updatedAt)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	json.Unmarshal([]byte(levels), &r.LevelMatch)
	json.Unmarshal([]byte(tags), &r.TagMatch)
	json.Unmarshal([]byte(channels), &r.Channels)
	r.Enabled = enabled != 0
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &r, nil
}

func scanRouteRows(rows *sql.Rows) (*model.Route, error) {
	var r model.Route
	var enabled int
	var levels, tags, channels string
	var createdAt, updatedAt string
	err := rows.Scan(&r.ID, &r.Name, &r.Priority, &enabled, &r.SourceMatch, &levels, &tags, &channels, &createdAt, &updatedAt)
	if err != nil {
		return nil, err
	}
	json.Unmarshal([]byte(levels), &r.LevelMatch)
	json.Unmarshal([]byte(tags), &r.TagMatch)
	json.Unmarshal([]byte(channels), &r.Channels)
	r.Enabled = enabled != 0
	r.CreatedAt, _ = time.Parse(time.RFC3339Nano, createdAt)
	r.UpdatedAt, _ = time.Parse(time.RFC3339Nano, updatedAt)
	return &r, nil
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}
