package event

import (
	"errors"
	"time"
)

// ValidateError is a field-level validation error.
type ValidateError struct {
	Field  string
	Reason string
}

func (e *ValidateError) Error() string { return e.Field + ": " + e.Reason }

// ValidationError aggregates one or more field errors.
type ValidationError struct {
	Fields []*ValidateError
}

func (v *ValidationError) Error() string { return "validation failed" }

// ErrInvalid is the sentinel for an invalid event payload.
var ErrInvalid = errors.New("invalid event")

// Input is the API payload for reporting an event.
type Input struct {
	Source     string            `json:"source"`
	Level      string            `json:"level"`
	Title      string            `json:"title"`
	Message    string            `json:"message"`
	OccurredAt int64             `json:"occurred_at"`
	Tags       map[string]string `json:"tags"`
	DedupKey   string            `json:"dedup_key"`
}

// Validate checks the input fields and returns a *ValidationError on failure.
func Validate(in *Input, now time.Time, clockSkew int64) error {
	var fields []*ValidateError
	if in.Source == "" {
		fields = append(fields, &ValidateError{Field: "source", Reason: "must not be empty"})
	}
	if in.Level == "" {
		fields = append(fields, &ValidateError{Field: "level", Reason: "must not be empty"})
	}
	if in.OccurredAt <= 0 {
		fields = append(fields, &ValidateError{Field: "occurred_at", Reason: "must be a positive unix timestamp"})
	} else if in.OccurredAt > now.Unix()+clockSkew {
		fields = append(fields, &ValidateError{Field: "occurred_at", Reason: "must not be in the future beyond tolerance"})
	}
	seen := map[string]bool{}
	for k := range in.Tags {
		if k == "" {
			fields = append(fields, &ValidateError{Field: "tags", Reason: "keys must not be empty"})
		}
		if seen[k] {
			fields = append(fields, &ValidateError{Field: "tags", Reason: "duplicate key " + k})
		}
		seen[k] = true
	}
	if len(fields) > 0 {
		return &ValidationError{Fields: fields}
	}
	return nil
}
