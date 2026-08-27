// Package rule implements route condition matching, priority ordering and conflict validation.
package rule

import (
	"errors"
	"strings"

	"alert-event-router/internal/model"
)

// Route validation errors.
var (
	ErrEmptyName      = errors.New("rule: name must not be empty")
	ErrEmptySource    = errors.New("rule: source_match must not be empty")
	ErrEmptyLevels    = errors.New("rule: level_match must not be empty")
	ErrEmptyLevel     = errors.New("rule: level_match must not contain empty items")
	ErrDuplicateLevel = errors.New("rule: level_match must not contain duplicate values")
	ErrNoChannels     = errors.New("rule: channels must not be empty")
	ErrUnknownChannel = errors.New("rule: channel type must be one of email, sms, webhook")
)

// Match reports whether an event satisfies a route's conditions.
func Match(r *model.Route, source, level string, tags map[string]string) bool {
	if !r.Enabled {
		return false
	}
	if r.SourceMatch != "*" && r.SourceMatch != source {
		return false
	}
	if !containsFold(r.LevelMatch, level) {
		return false
	}
	for k, v := range r.TagMatch {
		if ev, ok := tags[k]; !ok || ev != v {
			return false
		}
	}
	return true
}

// Select returns the highest-priority enabled route that matches the event, or nil.
func Select(routes []model.Route, source, level string, tags map[string]string) *model.Route {
	var best *model.Route
	for i := range routes {
		r := &routes[i]
		if !Match(r, source, level, tags) {
			continue
		}
		if best == nil || r.Priority > best.Priority {
			best = r
		}
	}
	return best
}

// Validate checks a route's conditions for internal contradictions.
func Validate(r *model.Route) error {
	if strings.TrimSpace(r.Name) == "" {
		return ErrEmptyName
	}
	if r.SourceMatch == "" {
		return ErrEmptySource
	}
	if len(r.LevelMatch) == 0 {
		return ErrEmptyLevels
	}
	seen := map[string]bool{}
	for _, l := range r.LevelMatch {
		if l == "" {
			return ErrEmptyLevel
		}
		if seen[l] {
			return ErrDuplicateLevel
		}
		seen[l] = true
	}
	if err := validateChannels(r.Channels); err != nil {
		return err
	}
	return nil
}

// validateChannels ensures every route channel declares a known type.
func validateChannels(channels []model.ChannelConfig) error {
	if len(channels) == 0 {
		return ErrNoChannels
	}
	valid := make(map[string]bool, len(model.DeliveredChannels))
	for _, c := range model.DeliveredChannels {
		valid[c] = true
	}
	for _, ch := range channels {
		if !valid[ch.Type] {
			return ErrUnknownChannel
		}
	}
	return nil
}

func containsFold(list []string, v string) bool {
	for _, l := range list {
		if strings.EqualFold(l, v) {
			return true
		}
	}
	return false
}
