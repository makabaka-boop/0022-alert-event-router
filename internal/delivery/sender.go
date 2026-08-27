// Package delivery defines channel senders and their registry.
package delivery

import (
	"fmt"

	"alert-event-router/internal/model"
)

// Result is the outcome of a single channel send attempt.
type Result struct {
	Success bool
	Error   string
}

// Sender delivers an event over a specific channel.
type Sender interface {
	// Channel returns the channel type this sender handles.
	Channel() string
	// Target extracts a usable target from the channel config.
	Target(cfg map[string]string) string
	// Send attempts to deliver the event.
	Send(cfg map[string]string, ev *model.Event) Result
}

// Registry maps channel types to their senders.
type Registry struct {
	senders map[string]Sender
	closed  chan struct{}
}

// NewRegistry builds a registry with the given senders registered.
func NewRegistry(senders ...Sender) *Registry {
	r := &Registry{
		senders: map[string]Sender{},
		closed:  make(chan struct{}),
	}
	for _, s := range senders {
		r.senders[s.Channel()] = s
	}
	return r
}

// Close releases resources held by the registry.
func (r *Registry) Close() {
	close(r.closed)
}

// Get returns the sender for a channel type, or an error if unavailable.
func (r *Registry) Get(channel string) (Sender, error) {
	s, ok := r.senders[channel]
	if !ok {
		return nil, fmt.Errorf("delivery: no sender registered for channel %q", channel)
	}
	return s, nil
}
