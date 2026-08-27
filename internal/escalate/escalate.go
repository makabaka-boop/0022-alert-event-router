// Package escalate implements failure escalation policies that switch a
// delivery to a higher-priority fallback channel once a threshold of failures
// is reached.
package escalate

import (
	"alert-event-router/internal/model"
)

// Policy describes how channels escalate when one fails.
type Policy struct {
	// Threshold is the number of failures on a channel before escalation.
	Threshold int
	// ChannelOrder is the preferred channel fallback order (first is primary).
	ChannelOrder []string
}

// DefaultPolicy returns a webhook->sms->email escalation order.
func DefaultPolicy() Policy {
	return Policy{
		Threshold:    3,
		ChannelOrder: []string{model.ChannelWebhook, model.ChannelSMS, model.ChannelEmail},
	}
}

// PickFallback returns the next channel after the failed one according to the
// order, or "" when there is no fallback.
func (p Policy) PickFallback(current string) string {
	idx := -1
	for i, c := range p.ChannelOrder {
		if c == current {
			idx = i
			break
		}
	}
	if idx < 0 || idx+1 >= len(p.ChannelOrder) {
		return ""
	}
	return p.ChannelOrder[idx+1]
}

// ShouldEscalate reports whether a failed delivery crossed the threshold.
func (p Policy) ShouldEscalate(attempts int) bool {
	return attempts > 0 && attempts%p.Threshold == 0
}
