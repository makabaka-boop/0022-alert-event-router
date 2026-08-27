// Package model defines the core entities, status constants and JSON tags.
package model

import "time"

// Event statuses.
const (
	EventReceived  = "RECEIVED"
	EventProcessed = "PROCESSED"
	EventDeduped   = "DEDUPED"
	EventFailed    = "FAILED"
)

// Delivery statuses.
const (
	DeliveryPending  = "PENDING"
	DeliverySending  = "SENDING"
	DeliverySuccess  = "SUCCESS"
	DeliveryFailed   = "FAILED"
	DeliveryRetrying = "RETRYING"
)

// Entity types for audit logging.
const (
	EntityEvent    = "event"
	EntityRoute    = "route"
	EntityDelivery = "delivery"
)

// Audit actions.
const (
	ActionCreate = "CREATE"
	ActionUpdate = "UPDATE"
	ActionDelete = "DELETE"
	ActionAck    = "ACK"
	ActionAssign = "ASSIGN"
	ActionNote   = "NOTE"
	ActionRetry  = "RETRY"
)

// Channel types.
const (
	ChannelEmail   = "email"
	ChannelSMS     = "sms"
	ChannelWebhook = "webhook"
)

// DeliveredChannels lists the channels a route may deliver over.
var DeliveredChannels = []string{ChannelEmail, ChannelSMS, ChannelWebhook}

// Event is a reported alert event.
type Event struct {
	ID         int64             `json:"id"`
	EventKey   string            `json:"event_key"`
	Source     string            `json:"source"`
	Level      string            `json:"level"`
	Title      string            `json:"title"`
	Message    string            `json:"message"`
	OccurredAt int64             `json:"occurred_at"`
	Tags       map[string]string `json:"tags"`
	RawPayload string            `json:"raw_payload"`
	Status     string            `json:"status"`
	DedupCount int               `json:"dedup_count"`
	CreatedAt  time.Time         `json:"created_at"`
	UpdatedAt  time.Time         `json:"updated_at"`
}

// Route is a routing rule matched against events.
type Route struct {
	ID          int64             `json:"id"`
	Name        string            `json:"name"`
	Priority    int               `json:"priority"`
	Enabled     bool              `json:"enabled"`
	SourceMatch string            `json:"source_match"`
	LevelMatch  []string          `json:"level_match"`
	TagMatch    map[string]string `json:"tag_match"`
	Channels    []ChannelConfig   `json:"channels"`
	CreatedAt   time.Time         `json:"created_at"`
	UpdatedAt   time.Time         `json:"updated_at"`
}

// ChannelConfig is one delivery channel definition inside a route.
type ChannelConfig struct {
	Type   string            `json:"type"`
	Config map[string]string `json:"config"`
}

// Delivery is a channel delivery record produced by route matching.
type Delivery struct {
	ID          int64      `json:"id"`
	EventID     int64      `json:"event_id"`
	RouteID     int64      `json:"route_id"`
	Channel     string     `json:"channel"`
	Target      string     `json:"target"`
	Status      string     `json:"status"`
	Attempts    int        `json:"attempts"`
	LastError   string     `json:"last_error"`
	NextRetryAt *time.Time `json:"next_retry_at"`
	SentAt      *time.Time `json:"sent_at"`
	CreatedAt   time.Time  `json:"created_at"`
	UpdatedAt   time.Time  `json:"updated_at"`
}

// AuditLog is an immutable record of a mutating operation.
type AuditLog struct {
	ID         int64     `json:"id"`
	EntityType string    `json:"entity_type"`
	EntityID   int64     `json:"entity_id"`
	Action     string    `json:"action"`
	Operator   string    `json:"operator"`
	Before     string    `json:"before"`
	After      string    `json:"after"`
	Reason     string    `json:"reason"`
	CreatedAt  time.Time `json:"created_at"`
}

// EventAckRequest is the payload for acknowledging an event.
type EventAckRequest struct {
	Operator string `json:"operator"`
	Reason   string `json:"reason"`
}

// EventAssignRequest is the payload for assigning an event to an operator.
type EventAssignRequest struct {
	Operator string `json:"operator"`
	Assignee string `json:"assignee"`
	Reason   string `json:"reason"`
}

// EventNoteRequest is the payload for adding a human note to an event.
type EventNoteRequest struct {
	Operator string `json:"operator"`
	Note     string `json:"note"`
}

// RetryRequest is the payload for a manual delivery retry.
type RetryRequest struct {
	Operator string `json:"operator"`
	Reason   string `json:"reason"`
}

// IsRetryable reports whether a delivery may be retried based on its status.
func IsRetryable(status string) bool {
	return status == DeliveryFailed || status == DeliveryRetrying
}
