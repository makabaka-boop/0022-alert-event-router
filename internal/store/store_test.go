package store

import (
	"path/filepath"
	"testing"
	"time"

	"alert-event-router/internal/model"
)

func openTestStore(t *testing.T) *Store {
	t.Helper()
	db := filepath.Join(t.TempDir(), "test.db")
	st, err := Open(db)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

func TestMigrateIdempotent(t *testing.T) {
	st := openTestStore(t)
	// Opening already ran migrations; run again to confirm idempotency.
	if err := st.migrate(); err != nil {
		t.Fatalf("second migrate failed: %v", err)
	}
	var n int
	if err := st.DB.QueryRow(`SELECT COUNT(*) FROM schema_migrations`).Scan(&n); err != nil {
		t.Fatalf("count migrations: %v", err)
	}
	if n == 0 {
		t.Fatal("expected migration version recorded")
	}
}

func TestForeignKeyCascadeCheck(t *testing.T) {
	st := openTestStore(t)
	// Inserting a delivery referencing a non-existent route must fail with
	// foreign keys enabled.
	d := &model.Delivery{
		EventID:   999,
		RouteID:   999,
		Channel:   model.ChannelWebhook,
		Target:    "http://x",
		Status:    model.DeliveryPending,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	if _, err := st.InsertDelivery(d); err == nil {
		t.Fatal("expected foreign key violation for delivery with missing event/route")
	}
}

func TestTransactionRollback(t *testing.T) {
	st := openTestStore(t)
	tx, err := st.DB.Begin()
	if err != nil {
		t.Fatalf("begin: %v", err)
	}
	ev := &model.Event{
		EventKey:   "tx-key",
		Source:     "s",
		Level:      "E",
		Title:      "t",
		Message:    "m",
		OccurredAt: 100,
		Tags:       map[string]string{},
		Status:     model.EventReceived,
		DedupCount: 1,
		CreatedAt:  time.Now().UTC(),
		UpdatedAt:  time.Now().UTC(),
	}
	raw := st.DB
	_ = raw
	if _, err := tx.Exec(
		`INSERT INTO events(event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		ev.EventKey, ev.Source, ev.Level, ev.Title, ev.Message, ev.OccurredAt, "{}", "", ev.Status, ev.DedupCount, ev.CreatedAt, ev.UpdatedAt,
	); err != nil {
		tx.Rollback()
		t.Fatalf("insert: %v", err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatalf("rollback: %v", err)
	}
	// After rollback the event must not be present.
	if _, err := st.FindEventByKey("tx-key"); err == nil {
		t.Fatal("expected rollback to remove inserted event")
	}
}
