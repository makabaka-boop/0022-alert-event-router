// Package event handles event validation, idempotent deduplication, persistence and route triggering.
package event

import (
	"encoding/json"
	"time"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/model"
	"alert-event-router/internal/ratelimit"
	"alert-event-router/internal/rule"
)

// Store is the persistence boundary used by the event service.
type Store interface {
	InsertEvent(*model.Event) (int64, error)
	FindEventByKey(string) (*model.Event, error)
	GetEvent(int64) (*model.Event, error)
	IncrementDedupCount(int64) error
	SetEventStatus(int64, string) error
	ListEvents(source, level string, from, to *int64, page, pageSize int) ([]model.Event, int, error)
	InsertDelivery(*model.Delivery) (int64, error)
	UpdateDeliveryResult(int64, delivery.Result) error
	ListDeliveriesByEvent(int64) ([]model.Delivery, error)
}

// RouteProvider supplies enabled routes for matching.
type RouteProvider interface {
	ListEnabledRoutes() ([]model.Route, error)
}

// IngestResult is the outcome of processing a reported event.
type IngestResult struct {
	ID            int64   `json:"id"`
	EventKey      string  `json:"event_key"`
	Deduped       bool    `json:"deduped"`
	DedupCount    int     `json:"dedup_count,omitempty"`
	MatchedRoutes []int64 `json:"matched_routes,omitempty"`
	DeliveryIDs   []int64 `json:"delivery_ids,omitempty"`
}

// Service orchestrates event ingestion.
type Service struct {
	store   Store
	routes  RouteProvider
	send    *delivery.Registry
	audit   *audit.Logger
	skew    int64
	limiter *ratelimit.Registry
}

// NewService builds the event service.
func NewService(s Store, routes RouteProvider, reg *delivery.Registry, al *audit.Logger, clockSkew int64) *Service {
	return &Service{store: s, routes: routes, send: reg, audit: al, skew: clockSkew}
}

// WithLimiter attaches a per-channel rate limiter/circuit breaker registry to
// the service. Returns svc for chaining.
func (svc *Service) WithLimiter(l *ratelimit.Registry) *Service {
	svc.limiter = l
	return svc
}

// Ingest validates, dedups, persists and triggers routing for an event.
func (svc *Service) Ingest(in *Input, raw string) (*IngestResult, error) {
	now := time.Now().UTC()
	if err := Validate(in, now, svc.skew); err != nil {
		return nil, err
	}
	key := ComputeKey(in)
	existing, _ := svc.store.FindEventByKey(key)
	if existing != nil {
		if err := svc.store.IncrementDedupCount(existing.ID); err != nil {
			return nil, err
		}
		return &IngestResult{ID: existing.ID, EventKey: key, Deduped: true, DedupCount: existing.DedupCount + 1}, nil
	}

	if in.Tags == nil {
		in.Tags = map[string]string{}
	}
	ev := &model.Event{
		EventKey:   key,
		Source:     in.Source,
		Level:      in.Level,
		Title:      in.Title,
		Message:    in.Message,
		OccurredAt: in.OccurredAt,
		Tags:       in.Tags,
		RawPayload: raw,
		Status:     model.EventReceived,
		DedupCount: 1,
		CreatedAt:  now,
		UpdatedAt:  now,
	}
	id, err := svc.store.InsertEvent(ev)
	if err != nil {
		return nil, err
	}
	ev.ID = id

	routes, err := svc.routes.ListEnabledRoutes()
	if err != nil {
		return nil, err
	}
	var matched []int64
	var deliveryIDs []int64
	var anyMatch bool
	for _, r := range routes {
		if !rule.Match(&r, ev.Source, ev.Level, ev.Tags) {
			continue
		}
		matched = append(matched, r.ID)
		anyMatch = true
		for _, ch := range r.Channels {
			did, derr := svc.dispatch(ev, &r, ch)
			if derr == nil {
				deliveryIDs = append(deliveryIDs, did)
			}
		}
	}
	if anyMatch {
		svc.store.SetEventStatus(id, model.EventProcessed)
	} else {
		svc.store.SetEventStatus(id, model.EventFailed)
	}
	if svc.audit != nil {
		svc.audit.Record(model.EntityEvent, id, model.ActionCreate, "system", "event ingested", nil, map[string]any{"status": ev.Status, "event_key": key})
	}
	return &IngestResult{ID: id, EventKey: key, Deduped: false, MatchedRoutes: matched, DeliveryIDs: deliveryIDs}, nil
}

func (svc *Service) dispatch(ev *model.Event, r *model.Route, ch model.ChannelConfig) (int64, error) {
	sender, err := svc.send.Get(ch.Type)
	if err != nil {
		return 0, err
	}
	target := sender.Target(ch.Config)
	d := &model.Delivery{
		EventID:   ev.ID,
		RouteID:   r.ID,
		Channel:   ch.Type,
		Target:    target,
		Status:    model.DeliverySending,
		Attempts:  1,
		CreatedAt: time.Now().UTC(),
		UpdatedAt: time.Now().UTC(),
	}
	did, err := svc.store.InsertDelivery(d)
	if err != nil {
		return 0, err
	}
	res := svc.sendForChannel(sender, ch, ev)
	return did, svc.store.UpdateDeliveryResult(did, res)
}

func (svc *Service) sendForChannel(sender delivery.Sender, ch model.ChannelConfig, ev *model.Event) delivery.Result {
	if svc.limiter == nil {
		return sender.Send(ch.Config, ev)
	}
	lim := svc.limiter.Get(ch.Type)
	if !lim.Permit() {
		return delivery.Result{Success: false, Error: "channel rate limited or circuit open"}
	}
	res := sender.Send(ch.Config, ev)
	svc.recordChannelResult(lim, res)
	return res
}

func (svc *Service) recordChannelResult(lim *ratelimit.Limiter, res delivery.Result) {
	if res.Success {
		lim.Success()
		return
	}
	lim.Failure()
}

// Raw marshals an input for raw_payload storage.
func Raw(in *Input) string {
	b, err := json.Marshal(in)
	if err != nil {
		return ""
	}
	return string(b)
}
