package worker

import (
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"alert-event-router/internal/delivery"
	"alert-event-router/internal/model"
	storepkg "alert-event-router/internal/store"
)

func TestBackoffExponential(t *testing.T) {
	base := 2 * time.Second
	max := 2 * time.Minute
	cases := []struct {
		attempt int
		want    time.Duration
	}{
		{1, 2 * time.Second},
		{2, 4 * time.Second},
		{3, 8 * time.Second},
		{4, 16 * time.Second},
	}
	for _, c := range cases {
		if got := backoff(base, max, c.attempt); got != c.want {
			t.Fatalf("backoff(%d) = %v, want %v", c.attempt, got, c.want)
		}
	}
}

func TestBackoffCappedAtMax(t *testing.T) {
	got := backoff(2*time.Second, 30*time.Second, 10)
	if got != 30*time.Second {
		t.Fatalf("expected cap at max, got %v", got)
	}
}

func TestBackoffNonPositiveAttempt(t *testing.T) {
	if got := backoff(2*time.Second, time.Minute, 0); got != 2*time.Second {
		t.Fatalf("expected base for zero attempt, got %v", got)
	}
}

func TestChannelConfig(t *testing.T) {
	if got := channelConfig("email", "a@b.c")["to"]; got != "a@b.c" {
		t.Fatalf("email target mismatch: %q", got)
	}
	if got := channelConfig("sms", "123")["phone"]; got != "123" {
		t.Fatalf("sms target mismatch: %q", got)
	}
	if got := channelConfig("webhook", "http://x")["url"]; got != "http://x" {
		t.Fatalf("webhook target mismatch: %q", got)
	}
	if m := channelConfig("unknown", "x"); len(m) != 0 {
		t.Fatalf("expected empty config for unknown channel, got %v", m)
	}
}

type fakeSender struct {
	channel string
	success bool
}

func (f *fakeSender) Channel() string                 { return f.channel }
func (f *fakeSender) Target(map[string]string) string { return "target" }
func (f *fakeSender) Send(map[string]string, *model.Event) delivery.Result {
	return delivery.Result{Success: f.success, Error: "boom"}
}

type fakeStore struct {
	deliveries []model.Delivery
	route      *model.Route
	event      *model.Event
	escalated  int
	channel    string
}

func (f *fakeStore) ListRetryableDeliveries(time.Time, int) ([]model.Delivery, error) {
	return f.deliveries, nil
}
func (f *fakeStore) GetDelivery(id int64) (*model.Delivery, error) {
	for i := range f.deliveries {
		if f.deliveries[i].ID == id {
			return &f.deliveries[i], nil
		}
	}
	return nil, nil
}
func (f *fakeStore) GetEvent(int64) (*model.Event, error) { return f.event, nil }
func (f *fakeStore) GetRoute(int64) (*model.Route, error) { return f.route, nil }
func (f *fakeStore) MarkRetryAttempt(id int64, attempts int, status, lastError string, nextRetry *time.Time, sentAt *time.Time) error {
	return nil
}
func (f *fakeStore) EscalateChannel(id int64, channel string) error {
	f.escalated++
	f.channel = channel
	return nil
}

type fakeRegistry struct {
	senders map[string]delivery.Sender
}

func (r *fakeRegistry) Get(ch string) (delivery.Sender, error) {
	return r.senders[ch], nil
}

func TestRetryOneEscalatesAtThreshold(t *testing.T) {
	route := &model.Route{
		ID:       1,
		Channels: []model.ChannelConfig{{Type: "webhook"}, {Type: "sms"}},
	}
	event := &model.Event{ID: 10, Source: "s", Level: "E", Title: "t", Message: "m"}
	fs := &fakeStore{
		route: route,
		event: event,
	}
	w := New(fs, &fakeRegistry{senders: map[string]delivery.Sender{
		"webhook": &fakeSender{channel: "webhook", success: false},
		"sms":     &fakeSender{channel: "sms", success: false},
	}}, DefaultConfig())
	// Delivery has 3 attempts, which crosses the default threshold (3).
	d := &model.Delivery{ID: 1, EventID: 10, RouteID: 1, Channel: "webhook", Target: "http://x", Attempts: 3}
	if err := w.retryOne(d); err != nil {
		t.Fatalf("retryOne: %v", err)
	}
	if fs.escalated == 0 {
		t.Fatal("expected escalation to sms at threshold")
	}
	if fs.channel != "sms" {
		t.Fatalf("expected fallback channel sms, got %q", fs.channel)
	}
}

func TestRetryOneTerminalFailure(t *testing.T) {
	fs := &fakeStore{
		event: &model.Event{ID: 10, Source: "s", Level: "E", Title: "t", Message: "m"},
	}
	w := New(fs, &fakeRegistry{senders: map[string]delivery.Sender{
		"webhook": &fakeSender{channel: "webhook", success: false},
	}}, DefaultConfig())
	d := &model.Delivery{ID: 1, EventID: 10, RouteID: 1, Channel: "webhook", Target: "http://x", Attempts: 5}
	// attempts == MaxAttempts, so it is terminal without attempting again.
	if err := w.retryOne(d); err != nil {
		t.Fatalf("retryOne: %v", err)
	}
}

type recordedSend struct {
	eventID    int64
	deliveryID int64
}

type firstSendBlockingSender struct {
	mu           sync.Mutex
	calls        []recordedSend
	deliveryID   int64
	firstEntered chan struct{}
	releaseFirst chan struct{}
	firstOnce    sync.Once
	releaseOnce  sync.Once
}

func newFirstSendBlockingSender() *firstSendBlockingSender {
	return &firstSendBlockingSender{
		firstEntered: make(chan struct{}),
		releaseFirst: make(chan struct{}),
	}
}

func (s *firstSendBlockingSender) Channel() string { return model.ChannelWebhook }

func (s *firstSendBlockingSender) Target(cfg map[string]string) string {
	return cfg["url"]
}

func (s *firstSendBlockingSender) Send(_ map[string]string, event *model.Event) delivery.Result {
	s.mu.Lock()
	s.calls = append(s.calls, recordedSend{eventID: event.ID, deliveryID: s.deliveryID})
	callNumber := len(s.calls)
	s.mu.Unlock()

	if callNumber == 1 {
		s.firstOnce.Do(func() { close(s.firstEntered) })
		<-s.releaseFirst
	}
	return delivery.Result{Success: true}
}

func (s *firstSendBlockingSender) release() {
	s.releaseOnce.Do(func() { close(s.releaseFirst) })
}

func (s *firstSendBlockingSender) snapshot() []recordedSend {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]recordedSend(nil), s.calls...)
}

func insertSingleWebhookRoute(t *testing.T, st *storepkg.Store, source, level string, now time.Time) int64 {
	t.Helper()
	rows, err := st.DB.Query(`PRAGMA table_info(routes)`)
	if err != nil {
		t.Fatalf("inspect routes table: %v", err)
	}
	defer rows.Close()

	var columns []string
	var values []any
	for rows.Next() {
		var cid, notNull, primaryKey int
		var name, columnType string
		var defaultValue sql.NullString
		if err := rows.Scan(&cid, &name, &columnType, &notNull, &defaultValue, &primaryKey); err != nil {
			t.Fatalf("scan routes column: %v", err)
		}
		_ = cid
		lowerName := strings.ToLower(name)
		upperType := strings.ToUpper(columnType)
		if primaryKey != 0 && strings.Contains(upperType, "INT") {
			continue
		}

		var value any
		include := true
		switch {
		case lowerName == "name":
			value = "only-webhook-route"
		case strings.Contains(lowerName, "enabled"):
			value = 1
		case strings.Contains(lowerName, "channel"):
			value = `[{"type":"webhook","url":"https://example.invalid/hook"}]`
		case strings.Contains(lowerName, "source"):
			value = source
		case strings.Contains(lowerName, "level"):
			value = level
		case strings.Contains(lowerName, "match"):
			value = fmt.Sprintf(`{"source":%q,"level":%q}`, source, level)
		case strings.Contains(lowerName, "created"), strings.Contains(lowerName, "updated"):
			value = now
		case notNull != 0 && !defaultValue.Valid:
			switch {
			case strings.Contains(upperType, "INT"), strings.Contains(upperType, "REAL"), strings.Contains(upperType, "NUM"):
				value = 0
			default:
				value = ""
			}
		default:
			include = false
		}
		if include {
			columns = append(columns, name)
			values = append(values, value)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate routes columns: %v", err)
	}
	if len(columns) == 0 {
		t.Fatal("routes table has no insertable columns")
	}

	placeholders := make([]string, len(columns))
	for i := range placeholders {
		placeholders[i] = "?"
	}
	result, err := st.DB.Exec(
		fmt.Sprintf("INSERT INTO routes(%s) VALUES(%s)", strings.Join(columns, ","), strings.Join(placeholders, ",")),
		values...,
	)
	if err != nil {
		t.Fatalf("insert single webhook route: %v", err)
	}
	routeID, err := result.LastInsertId()
	if err != nil {
		t.Fatalf("single webhook route id: %v", err)
	}
	return routeID
}

func TestProcessDueDoesNotRetryDeliveryWhileInitialSendIsInFlight(t *testing.T) {
	st, err := storepkg.Open(filepath.Join(t.TempDir(), "in-flight-retry.db"))
	if err != nil {
		t.Fatalf("open temporary SQLite store: %v", err)
	}
	t.Cleanup(func() { st.Close() })

	now := time.Now().UTC()
	eventResult, err := st.DB.Exec(
		`INSERT INTO events(event_key, source, level, title, message, occurred_at, tags, raw_payload, status, dedup_count, created_at, updated_at)
		 VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`,
		"in-flight-event", "monitor", "critical", "disk full", "disk usage reached threshold", now.Unix(), `{}`, `{}`,
		model.EventReceived, 1, now, now,
	)
	if err != nil {
		t.Fatalf("insert event: %v", err)
	}
	eventID, err := eventResult.LastInsertId()
	if err != nil {
		t.Fatalf("event id: %v", err)
	}
	routeID := insertSingleWebhookRoute(t, st, "monitor", "critical", now)

	deliveryID, err := st.InsertDelivery(&model.Delivery{
		EventID:   eventID,
		RouteID:   routeID,
		Channel:   model.ChannelWebhook,
		Target:    "https://example.invalid/hook",
		Status:    model.DeliverySending,
		Attempts:  0,
		CreatedAt: now,
		UpdatedAt: now,
	})
	if err != nil {
		t.Fatalf("insert in-flight delivery: %v", err)
	}

	event, err := st.GetEvent(eventID)
	if err != nil {
		t.Fatalf("load event: %v", err)
	}
	sender := newFirstSendBlockingSender()
	sender.deliveryID = deliveryID
	registry := &fakeRegistry{senders: map[string]delivery.Sender{model.ChannelWebhook: sender}}
	w := New(st, registry, Config{
		PollInterval: 20 * time.Millisecond,
		MaxAttempts:  5,
		BaseDelay:    20 * time.Millisecond,
		MaxDelay:     time.Second,
		BatchSize:    10,
	})

	var initialSend sync.WaitGroup
	initialSend.Add(1)
	initialErr := make(chan error, 1)
	defer func() {
		sender.release()
		initialSend.Wait()
	}()
	go func() {
		defer initialSend.Done()
		result := sender.Send(map[string]string{"url": "https://example.invalid/hook"}, event)
		if !result.Success {
			initialErr <- fmt.Errorf("initial send failed: %s", result.Error)
			return
		}
		sentAt := time.Now().UTC()
		initialErr <- st.MarkRetryAttempt(deliveryID, 0, model.DeliverySuccess, "", nil, &sentAt)
	}()

	select {
	case <-sender.firstEntered:
	case <-time.After(2 * time.Second):
		t.Fatal("initial webhook send did not reach blocking barrier")
	}

	beforeRetry := sender.snapshot()
	if len(beforeRetry) != 1 {
		t.Fatalf("before ProcessDue sends = %v, want exactly one in-flight call", beforeRetry)
	}

	w.ProcessDue()
	sender.release()
	initialSend.Wait()
	if err := <-initialErr; err != nil {
		t.Fatalf("complete initial send: %v", err)
	}

	calls := sender.snapshot()
	for i, call := range calls {
		t.Logf("send call %d: event_id=%d delivery_id=%d", i+1, call.eventID, call.deliveryID)
		if call.eventID != eventID || call.deliveryID != deliveryID {
			t.Errorf("send call %d identifiers = event %d delivery %d, want event %d delivery %d", i+1, call.eventID, call.deliveryID, eventID, deliveryID)
		}
	}
	if len(calls) != 1 {
		t.Fatalf("same in-flight delivery was sent %d times; calls=%v, want exactly 1", len(calls), calls)
	}

	deliveries, err := st.ListDeliveriesByEvent(eventID)
	if err != nil {
		t.Fatalf("list deliveries for event: %v", err)
	}
	if len(deliveries) != 1 || deliveries[0].ID != deliveryID {
		t.Fatalf("persisted deliveries = %+v, want only delivery %d", deliveries, deliveryID)
	}
	got, err := st.GetDelivery(deliveryID)
	if err != nil {
		t.Fatalf("load completed delivery: %v", err)
	}
	if got.Status != model.DeliverySuccess || got.Attempts != 0 {
		t.Fatalf("completed delivery status=%q attempts=%d, want %q and 0 retry attempts", got.Status, got.Attempts, model.DeliverySuccess)
	}
}
