package stat

import (
	"testing"

	"alert-event-router/internal/model"
)

func TestSummarize(t *testing.T) {
	events := []model.Event{
		{Source: "a", Level: "ERROR", Status: "PROCESSED", DedupCount: 1},
		{Source: "a", Level: "ERROR", Status: "PROCESSED", DedupCount: 1},
		{Source: "b", Level: "WARN", Status: "DEDUPED", DedupCount: 3},
	}
	s := Summarize(events)
	if s.Total != 3 {
		t.Fatalf("total = %d, want 3", s.Total)
	}
	if s.Deduped != 1 {
		t.Fatalf("deduped = %d, want 1", s.Deduped)
	}
	if s.ByLevel["ERROR"] != 2 {
		t.Fatalf("ERROR count = %d, want 2", s.ByLevel["ERROR"])
	}
	if s.BySource["a"] != 2 || s.BySource["b"] != 0 {
		t.Fatalf("source counts wrong: %v", s.BySource)
	}
	if s.DedupSavings != 2 {
		t.Fatalf("dedup savings = %d, want 2", s.DedupSavings)
	}
}

func TestJitter(t *testing.T) {
	j := Jitter([]int64{100, 110, 120, 130})
	if j.Count != 3 {
		t.Fatalf("count = %d, want 3", j.Count)
	}
	if j.MinInterval != 10 || j.MaxInterval != 10 {
		t.Fatalf("interval range wrong: %+v", j)
	}
	if j.MeanInterval != 10 {
		t.Fatalf("mean = %v, want 10", j.MeanInterval)
	}
	if j.StdDevInterval != 0 {
		t.Fatalf("stddev = %v, want 0", j.StdDevInterval)
	}
}

func TestJitterSingleElement(t *testing.T) {
	j := Jitter([]int64{100})
	if j.Count != 1 {
		t.Fatalf("count = %d, want 1", j.Count)
	}
}
