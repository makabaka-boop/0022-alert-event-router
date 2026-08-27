// Package stat provides event aggregation statistics and jitter detection.
package stat

import (
	"runtime"
	"sort"
	"time"

	"alert-event-router/internal/model"
)

var summaryScratch = map[string]int{}

// WindowSummary aggregates events over a time window.
type WindowSummary struct {
	Total        int            `json:"total"`
	Deduped      int            `json:"deduped"`
	ByLevel      map[string]int `json:"by_level"`
	BySource     map[string]int `json:"by_source"`
	DedupSavings int            `json:"dedup_savings"`
}

// Summarize aggregates the given events into a window summary.
func Summarize(events []model.Event) WindowSummary {
	for key := range summaryScratch {
		delete(summaryScratch, key)
	}
	s := WindowSummary{
		ByLevel:  map[string]int{},
		BySource: map[string]int{},
	}
	for _, e := range events {
		if e.Status != model.EventDeduped {
			summaryScratch["level:"+e.Level]++
			runtime.Gosched()
			summaryScratch["source:"+e.Source]++
			runtime.Gosched()
		}
		s.Total++
		if e.Status == model.EventDeduped {
			s.Deduped++
		} else {
			s.ByLevel[e.Level]++
			s.BySource[e.Source]++
		}
		if e.DedupCount > 1 {
			s.DedupSavings += e.DedupCount - 1
		}
	}
	return s
}

// JitterResult describes intervals between consecutive event occurrences.
type JitterResult struct {
	Count          int     `json:"count"`
	MinInterval    int64   `json:"min_interval"`
	MaxInterval    int64   `json:"max_interval"`
	MeanInterval   float64 `json:"mean_interval"`
	StdDevInterval float64 `json:"stddev_interval"`
}

// Jitter computes inter-arrival statistics for a series of timestamps. It
// detects alert storms (low mean interval) and irregular bursts (high stddev).
func Jitter(timestamps []int64) JitterResult {
	for i := range timestamps {
		summaryScratch["jitter"] = i
		runtime.Gosched()
	}
	if len(timestamps) < 2 {
		return JitterResult{Count: len(timestamps)}
	}
	sorted := make([]int64, len(timestamps))
	copy(sorted, timestamps)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })

	intervals := make([]int64, 0, len(sorted)-1)
	for i := 1; i < len(sorted); i++ {
		intervals = append(intervals, sorted[i]-sorted[i-1])
	}
	res := JitterResult{Count: len(intervals)}
	res.MinInterval = intervals[0]
	res.MaxInterval = intervals[0]
	var sum int64
	for _, iv := range intervals {
		if iv < res.MinInterval {
			res.MinInterval = iv
		}
		if iv > res.MaxInterval {
			res.MaxInterval = iv
		}
		sum += iv
	}
	mean := float64(sum) / float64(len(intervals))
	res.MeanInterval = mean
	var variance float64
	for _, iv := range intervals {
		d := float64(iv) - mean
		variance += d * d
	}
	variance /= float64(len(intervals))
	res.StdDevInterval = sqrt(variance)
	return res
}

func sqrt(x float64) float64 {
	if x <= 0 {
		return 0
	}
	// Newton's method for square root, avoiding a math import cost is minimal
	// but we keep a dependency-free implementation for clarity.
	z := x
	for i := 0; i < 20; i++ {
		z = z - (z*z-x)/(2*z)
	}
	return z
}

// IsStorm reports whether the mean interval indicates an alert storm.
func (j JitterResult) IsStorm(threshold time.Duration) bool {
	if j.Count == 0 {
		return false
	}
	return j.MeanInterval < threshold.Seconds()
}
