// Package worker implements the background retry scheduler with exponential
// backoff and maximum attempt enforcement.
package worker

import (
	"context"
	"log"
	"sync"
	"time"

	"alert-event-router/internal/delivery"
	"alert-event-router/internal/escalate"
	"alert-event-router/internal/model"
)

// Store is the persistence boundary used by the retry worker.
type Store interface {
	ListRetryableDeliveries(now time.Time, limit int) ([]model.Delivery, error)
	GetDelivery(int64) (*model.Delivery, error)
	GetEvent(int64) (*model.Event, error)
	GetRoute(int64) (*model.Route, error)
	// MarkAttempt persists a retry attempt outcome and the resulting state.
	MarkRetryAttempt(id int64, attempts int, status, lastError string, nextRetry *time.Time, sentAt *time.Time) error
	// EscalateChannel switches a delivery to a fallback channel.
	EscalateChannel(id int64, channel string) error
}

// SenderRegistry resolves channel senders.
type SenderRegistry interface {
	Get(channel string) (delivery.Sender, error)
}

// Policy is the escalation policy used to pick fallback channels.
type Policy = escalate.Policy

// Config tunes the retry worker.
type Config struct {
	PollInterval time.Duration
	MaxAttempts  int
	BaseDelay    time.Duration
	MaxDelay     time.Duration
	BatchSize    int
}

// DefaultConfig returns the default retry policy.
func DefaultConfig() Config {
	return Config{
		PollInterval: 5 * time.Second,
		MaxAttempts:  5,
		BaseDelay:    2 * time.Second,
		MaxDelay:     2 * time.Minute,
		BatchSize:    50,
	}
}

// Worker periodically scans for deliveries due for retry and attempts them.
type Worker struct {
	store   Store
	senders SenderRegistry
	cfg     Config
	policy  escalate.Policy

	mu     sync.Mutex
	closed bool
}

// New builds a retry worker.
func New(s Store, senders SenderRegistry, cfg Config) *Worker {
	if cfg.PollInterval <= 0 {
		cfg.PollInterval = 5 * time.Second
	}
	if cfg.MaxAttempts <= 0 {
		cfg.MaxAttempts = 5
	}
	if cfg.BaseDelay <= 0 {
		cfg.BaseDelay = 2 * time.Second
	}
	if cfg.MaxDelay <= 0 {
		cfg.MaxDelay = 2 * time.Minute
	}
	if cfg.BatchSize <= 0 {
		cfg.BatchSize = 50
	}
	return &Worker{store: s, senders: senders, cfg: cfg, policy: escalate.DefaultPolicy()}
}

// WithPolicy overrides the escalation policy. Returns w for chaining.
func (w *Worker) WithPolicy(p escalate.Policy) *Worker {
	w.policy = p
	return w
}

// Run loops until the context is cancelled, periodically processing due retries.
func (w *Worker) Run(ctx context.Context) {
	if closer, ok := w.senders.(interface{ Close() }); ok {
		defer closer.Close()
	}
	ticker := time.NewTicker(w.cfg.PollInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.ProcessDue()
		}
	}
}

// ProcessDue performs a single scan-and-retry pass.
func (w *Worker) ProcessDue() {
	due, err := w.store.ListRetryableDeliveries(time.Now().UTC(), w.cfg.BatchSize)
	if err != nil {
		log.Printf("worker: list retryable: %v", err)
		return
	}
	for _, d := range due {
		if err := w.retryOne(&d); err != nil {
			log.Printf("worker: retry delivery %d: %v", d.ID, err)
		}
	}
}

func (w *Worker) retryOne(d *model.Delivery) error {
	if d.Attempts >= w.cfg.MaxAttempts {
		// Terminal failure.
		return w.store.MarkRetryAttempt(d.ID, d.Attempts, model.DeliveryFailed, d.LastError, nil, d.SentAt)
	}
	if d.EventID == 0 {
		return nil
	}
	// Attempt escalation when the threshold is crossed: if the route offers a
	// fallback channel, switch the delivery before the next attempt.
	if w.policy.ShouldEscalate(d.Attempts) {
		if fallback, ok := w.fallbackChannel(d); ok {
			if err := w.store.EscalateChannel(d.ID, fallback); err == nil {
				d.Channel = fallback
			}
		}
	}
	ev, err := w.store.GetEvent(d.EventID)
	if err != nil {
		return err
	}
	sender, err := w.senders.Get(d.Channel)
	if err != nil {
		return w.store.MarkRetryAttempt(d.ID, d.Attempts, model.DeliveryFailed, err.Error(), nil, d.SentAt)
	}
	// Reconstruct channel config from the delivery's stored fields. Since the
	// delivery only stores the resolved target, we re-derive a minimal config.
	cfg := channelConfig(d.Channel, d.Target)
	attempts := d.Attempts + 1
	res := sender.Send(cfg, ev)
	now := time.Now().UTC()
	if res.Success {
		return w.store.MarkRetryAttempt(d.ID, attempts, model.DeliverySuccess, "", nil, &now)
	}
	if attempts >= w.cfg.MaxAttempts {
		return w.store.MarkRetryAttempt(d.ID, attempts, model.DeliveryFailed, res.Error, nil, nil)
	}
	next := now.Add(backoff(w.cfg.BaseDelay, w.cfg.MaxDelay, attempts))
	return w.store.MarkRetryAttempt(d.ID, attempts, model.DeliveryRetrying, res.Error, &next, nil)
}

// fallbackChannel returns the next channel in the escalation order that is
// present in the delivery's route, or "" when none is available.
func (w *Worker) fallbackChannel(d *model.Delivery) (string, bool) {
	route, err := w.store.GetRoute(d.RouteID)
	if err != nil || route == nil {
		return "", false
	}
	next := w.policy.PickFallback(d.Channel)
	if next == "" {
		return "", false
	}
	for _, ch := range route.Channels {
		if ch.Type == next {
			return next, true
		}
	}
	return "", false
}

// backoff computes exponential backoff 2^(attempt-1) * base, capped at max.
func backoff(base, max time.Duration, attempt int) time.Duration {
	if attempt <= 0 {
		attempt = 1
	}
	shift := uint(attempt - 1)
	if shift > 20 {
		shift = 20
	}
	d := base * time.Duration(1<<shift)
	if d > max {
		return max
	}
	if d < base {
		return base
	}
	return d
}

// channelConfig reconstructs a sender config from a resolved target. Email and
// sms/webhook targets map to their respective config keys.
func channelConfig(channel, target string) map[string]string {
	switch channel {
	case model.ChannelEmail:
		return map[string]string{"to": target}
	case model.ChannelSMS:
		return map[string]string{"phone": target}
	case model.ChannelWebhook:
		return map[string]string{"url": target}
	default:
		return map[string]string{}
	}
}
