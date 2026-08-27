package event

import "testing"

func TestComputeKeyStable(t *testing.T) {
	a := &Input{Source: "s", Level: "E", Title: "t", Message: "m", OccurredAt: 100, Tags: map[string]string{"b": "2", "a": "1"}}
	b := &Input{Source: "s", Level: "E", Title: "t", Message: "m", OccurredAt: 100, Tags: map[string]string{"a": "1", "b": "2"}}
	if ComputeKey(a) != ComputeKey(b) {
		t.Fatal("expected tag order to not affect key")
	}
	c := &Input{Source: "s", Level: "E", Title: "t", Message: "m", OccurredAt: 101, Tags: map[string]string{"a": "1", "b": "2"}}
	if ComputeKey(a) == ComputeKey(c) {
		t.Fatal("expected different key for different occurred_at")
	}
	d := &Input{Source: "s", Level: "E", Title: "t", Message: "m", OccurredAt: 100, DedupKey: "x", Tags: map[string]string{"a": "1", "b": "2"}}
	if ComputeKey(a) == ComputeKey(d) {
		t.Fatal("expected different key for different dedup_key")
	}
}
