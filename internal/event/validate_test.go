package event

import (
	"testing"
	"time"
)

func TestValidateRejectsMissingFields(t *testing.T) {
	now := time.Now()
	err := Validate(&Input{}, now, 300)
	verr, ok := err.(*ValidationError)
	if !ok {
		t.Fatalf("expected ValidationError, got %v", err)
	}
	if len(verr.Fields) < 3 {
		t.Fatalf("expected source, level, occurred_at errors, got %d", len(verr.Fields))
	}
}

func TestValidateRejectsFutureTimestamp(t *testing.T) {
	now := time.Now()
	in := &Input{Source: "s", Level: "E", OccurredAt: now.Unix() + 10000}
	err := Validate(in, now, 300)
	if _, ok := err.(*ValidationError); !ok {
		t.Fatalf("expected validation error for future timestamp, got %v", err)
	}
}

func TestValidateRejectsBadTags(t *testing.T) {
	now := time.Now()
	in := &Input{Source: "s", Level: "E", OccurredAt: now.Unix(), Tags: map[string]string{"": "v", "k": "1"}}
	err := Validate(in, now, 300)
	if _, ok := err.(*ValidationError); !ok {
		t.Fatal("expected validation error for empty tag key")
	}
}

func TestValidateAcceptsValid(t *testing.T) {
	now := time.Now()
	in := &Input{Source: "s", Level: "E", OccurredAt: now.Unix(), Tags: map[string]string{"k": "v"}}
	if err := Validate(in, now, 300); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}
