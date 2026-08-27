package worker

import (
	"context"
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

func TestWorkerRunReusableAcrossCanceledContexts(t *testing.T) {
	registry := delivery.NewRegistry(&fakeSender{channel: "webhook", success: true})
	w := New(&fakeStore{}, registry, DefaultConfig())

	firstCtx, cancelFirst := context.WithCancel(context.Background())
	cancelFirst()
	w.Run(firstCtx)

	secondCtx, cancelSecond := context.WithCancel(context.Background())
	cancelSecond()
	w.Run(secondCtx)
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
