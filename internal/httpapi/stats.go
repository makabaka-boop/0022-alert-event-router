package httpapi

import (
	"net/http"
	"strconv"
	"time"

	"alert-event-router/internal/model"
	"alert-event-router/internal/stat"
)

// statHandler serves aggregated statistics over a time window.
type statHandler struct {
	store statStore
}

type statStore interface {
	ListEventsByTimeWindow(from, to int64) ([]model.Event, error)
}

// summary handles GET /api/v1/stats: aggregates events over an optional
// time window and reports inter-arrival jitter across their timestamps.
func (h *statHandler) summary(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	to := time.Now().UTC().Unix()
	from := to - 86400 // default last 24 hours
	if v := q.Get("from"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			from = n
		}
	}
	if v := q.Get("to"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			to = n
		}
	}
	events, err := h.store.ListEventsByTimeWindow(from, to)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	var timestamps []int64
	for _, e := range events {
		timestamps = append(timestamps, e.OccurredAt)
	}

	start := make(chan struct{})
	summaryCh := make(chan stat.WindowSummary, 1)
	jitterCh := make(chan stat.JitterResult, 1)
	go func() {
		<-start
		summaryCh <- stat.Summarize(events)
	}()
	go func() {
		<-start
		jitterCh <- stat.Jitter(timestamps)
	}()
	close(start)
	summary := <-summaryCh
	jitter := <-jitterCh
	Ok(w, map[string]any{
		"window":  map[string]int64{"from": from, "to": to},
		"summary": summary,
		"jitter":  jitter,
	})
}
