package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"sync"
	"testing"
)

func TestStatsConcurrentRequestsReturnIsolatedExactResults(t *testing.T) {
	previousProcs := runtime.GOMAXPROCS(4)
	t.Cleanup(func() { runtime.GOMAXPROCS(previousProcs) })

	srv, _ := newTestServer(t)
	const (
		eventCount   = 384
		requestCount = 12
		firstTime    = int64(1700000000)
	)

	for i := 0; i < eventCount; i++ {
		level := "ERROR"
		if i%2 == 1 {
			level = "WARN"
		}
		resp := postJSON(t, srv.URL+"/api/v1/events", map[string]any{
			"source":      fmt.Sprintf("stats-source-%03d", i),
			"level":       level,
			"title":       fmt.Sprintf("stats-event-%03d", i),
			"message":     "concurrent stats fixture",
			"occurred_at": firstTime + int64(i),
			"tags":        map[string]string{"fixture": "stats-race"},
		})
		if resp.StatusCode != http.StatusCreated {
			resp.Body.Close()
			t.Fatalf("create fixture event %d: status = %d, want %d", i, resp.StatusCode, http.StatusCreated)
		}
		resp.Body.Close()
	}

	type statsResponse struct {
		Summary struct {
			Total        int            `json:"total"`
			Deduped      int            `json:"deduped"`
			ByLevel      map[string]int `json:"by_level"`
			BySource     map[string]int `json:"by_source"`
			DedupSavings int            `json:"dedup_savings"`
		} `json:"summary"`
		Jitter struct {
			Count          int     `json:"count"`
			MinInterval    int64   `json:"min_interval"`
			MaxInterval    int64   `json:"max_interval"`
			MeanInterval   float64 `json:"mean_interval"`
			StdDevInterval float64 `json:"stddev_interval"`
		} `json:"jitter"`
	}
	type requestResult struct {
		status int
		body   statsResponse
		err    error
	}

	results := make([]requestResult, requestCount)
	ready := make(chan struct{}, requestCount)
	start := make(chan struct{})
	var finished sync.WaitGroup
	finished.Add(requestCount)
	statsURL := fmt.Sprintf("%s/api/v1/stats?from=%d&to=%d", srv.URL, firstTime-1, firstTime+eventCount)

	for i := range results {
		go func(index int) {
			defer finished.Done()
			ready <- struct{}{}
			<-start

			resp, err := srv.Client().Get(statsURL)
			if err != nil {
				results[index].err = err
				return
			}
			defer resp.Body.Close()
			results[index].status = resp.StatusCode
			results[index].err = json.NewDecoder(resp.Body).Decode(&results[index].body)
		}(i)
	}
	for i := 0; i < requestCount; i++ {
		<-ready
	}
	close(start)
	finished.Wait()

	for i, result := range results {
		if result.err != nil {
			t.Fatalf("stats request %d: %v", i, result.err)
		}
		if result.status != http.StatusOK {
			t.Fatalf("stats request %d: status = %d, want %d", i, result.status, http.StatusOK)
		}
		summary := result.body.Summary
		if summary.Total != eventCount || summary.Deduped != 0 || summary.DedupSavings != 0 {
			t.Fatalf("stats request %d: summary totals = %+v, want total=%d deduped=0 dedup_savings=0", i, summary, eventCount)
		}
		if summary.ByLevel["ERROR"] != eventCount/2 || summary.ByLevel["WARN"] != eventCount/2 || len(summary.ByLevel) != 2 {
			t.Fatalf("stats request %d: by_level = %v, want ERROR=%d WARN=%d only", i, summary.ByLevel, eventCount/2, eventCount/2)
		}
		if len(summary.BySource) != eventCount {
			t.Fatalf("stats request %d: source count = %d, want %d", i, len(summary.BySource), eventCount)
		}
		for sourceIndex := 0; sourceIndex < eventCount; sourceIndex++ {
			source := fmt.Sprintf("stats-source-%03d", sourceIndex)
			if summary.BySource[source] != 1 {
				t.Fatalf("stats request %d: source %q count = %d, want 1", i, source, summary.BySource[source])
			}
		}

		jitter := result.body.Jitter
		if jitter.Count != eventCount-1 || jitter.MinInterval != 1 || jitter.MaxInterval != 1 || jitter.MeanInterval != 1 || jitter.StdDevInterval != 0 {
			t.Fatalf("stats request %d: jitter = %+v, want count=%d and uniform one-second intervals", i, jitter, eventCount-1)
		}
	}
}
