package worker

import (
	"runtime"
	"sync"
	"testing"
	"time"

	"alert-event-router/internal/delivery"
	"alert-event-router/internal/model"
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

type processDueStore struct {
	delivery    model.Delivery
	event       *model.Event
	listStarted chan struct{}
	listRelease chan struct{}

	mu              sync.Mutex
	listCalls       int
	getEventCalls   int
	markCalls       int
	markedID        int64
	markedAttempts  int
	markedStatus    string
	markedLastError string
	markedNextRetry *time.Time
	markedSentAt    *time.Time
}

func (s *processDueStore) ListRetryableDeliveries(time.Time, int) ([]model.Delivery, error) {
	s.mu.Lock()
	s.listCalls++
	s.mu.Unlock()
	close(s.listStarted)
	<-s.listRelease
	return []model.Delivery{s.delivery}, nil
}

func (s *processDueStore) GetDelivery(int64) (*model.Delivery, error) {
	return nil, nil
}

func (s *processDueStore) GetEvent(int64) (*model.Event, error) {
	s.mu.Lock()
	s.getEventCalls++
	s.mu.Unlock()
	return s.event, nil
}

func (s *processDueStore) GetRoute(int64) (*model.Route, error) {
	return nil, nil
}

func (s *processDueStore) MarkRetryAttempt(id int64, attempts int, status, lastError string, nextRetry *time.Time, sentAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.markCalls++
	s.markedID = id
	s.markedAttempts = attempts
	s.markedStatus = status
	s.markedLastError = lastError
	s.markedNextRetry = nextRetry
	s.markedSentAt = sentAt
	return nil
}

func (s *processDueStore) EscalateChannel(int64, string) error {
	return nil
}

type processDueStoreSnapshot struct {
	listCalls       int
	getEventCalls   int
	markCalls       int
	markedID        int64
	markedAttempts  int
	markedStatus    string
	markedLastError string
	markedNextRetry *time.Time
	markedSentAt    *time.Time
}

func (s *processDueStore) snapshot() processDueStoreSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return processDueStoreSnapshot{
		listCalls:       s.listCalls,
		getEventCalls:   s.getEventCalls,
		markCalls:       s.markCalls,
		markedID:        s.markedID,
		markedAttempts:  s.markedAttempts,
		markedStatus:    s.markedStatus,
		markedLastError: s.markedLastError,
		markedNextRetry: s.markedNextRetry,
		markedSentAt:    s.markedSentAt,
	}
}

type processDueSender struct {
	mu      sync.Mutex
	calls   int
	eventID int64
	target  string
}

func (s *processDueSender) Channel() string { return model.ChannelWebhook }

func (s *processDueSender) Target(map[string]string) string { return "" }

func (s *processDueSender) Send(cfg map[string]string, event *model.Event) delivery.Result {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	s.eventID = event.ID
	s.target = cfg["url"]
	return delivery.Result{Success: true}
}

func (s *processDueSender) snapshot() (calls int, eventID int64, target string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.calls, s.eventID, s.target
}

func TestProcessDueSingleDeliveryReturnsAfterOneSuccessfulRetry(t *testing.T) {
	listStarted := make(chan struct{})
	listRelease := make(chan struct{})
	store := &processDueStore{
		delivery: model.Delivery{
			ID:       41,
			EventID:  73,
			RouteID:  5,
			Channel:  model.ChannelWebhook,
			Target:   "https://alerts.example.test/retry",
			Attempts: 0,
		},
		event: &model.Event{
			ID:      73,
			Source:  "scheduler",
			Level:   "warning",
			Title:   "due alert",
			Message: "retry me",
		},
		listStarted: listStarted,
		listRelease: listRelease,
	}
	sender := &processDueSender{}
	worker := New(store, &fakeRegistry{senders: map[string]delivery.Sender{
		model.ChannelWebhook: sender,
	}}, DefaultConfig())

	done := make(chan struct{})
	var scanWG sync.WaitGroup
	scanWG.Add(1)
	startedAt := time.Now()
	go func() {
		defer scanWG.Done()
		worker.ProcessDue()
		close(done)
	}()

	startTimer := time.NewTimer(time.Second)
	select {
	case <-listStarted:
		if !startTimer.Stop() {
			<-startTimer.C
		}
		close(listRelease)
	case <-startTimer.C:
		close(listRelease)
		t.Fatal("ProcessDue did not reach the retryable-delivery query within 1s")
	}

	completed := false
	completionTimer := time.NewTimer(750 * time.Millisecond)
	select {
	case <-done:
		completed = true
		if !completionTimer.Stop() {
			<-completionTimer.C
		}
		scanWG.Wait()
	case <-completionTimer.C:
		stack := make([]byte, 64<<10)
		n := runtime.Stack(stack, true)
		t.Errorf("ProcessDue remained blocked for %s after storage released one due delivery with event ID 73; goroutine dump:\n%s", time.Since(startedAt), stack[:n])
	}

	storeState := store.snapshot()
	sendCalls, sentEventID, sentTarget := sender.snapshot()
	if storeState.listCalls != 1 {
		t.Errorf("retryable-delivery queries = %d, want 1", storeState.listCalls)
	}
	if sendCalls != 1 {
		t.Errorf("sender calls = %d, want 1", sendCalls)
	}
	if sentEventID != 73 {
		t.Errorf("sent event ID = %d, want 73", sentEventID)
	}
	if sentTarget != "https://alerts.example.test/retry" {
		t.Errorf("sender target = %q, want %q", sentTarget, "https://alerts.example.test/retry")
	}
	if storeState.getEventCalls != 1 {
		t.Errorf("event reads = %d, want 1", storeState.getEventCalls)
	}
	if storeState.markCalls != 1 {
		t.Errorf("persisted retry outcomes = %d, want 1", storeState.markCalls)
	}
	if storeState.markedID != 41 || storeState.markedAttempts != 1 {
		t.Errorf("persisted delivery/attempt = %d/%d, want 41/1", storeState.markedID, storeState.markedAttempts)
	}
	if storeState.markedStatus != model.DeliverySuccess {
		t.Errorf("persisted status = %q, want %q", storeState.markedStatus, model.DeliverySuccess)
	}
	if storeState.markedLastError != "" || storeState.markedNextRetry != nil || storeState.markedSentAt == nil {
		t.Errorf("persisted success fields = lastError %q, nextRetry %v, sentAt %v; want empty, nil, non-nil", storeState.markedLastError, storeState.markedNextRetry, storeState.markedSentAt)
	}
	if !completed {
		t.Error("single-pass scan did not return, so later due alerts cannot enter another retry scan")
	}
}
