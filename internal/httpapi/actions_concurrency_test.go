package httpapi

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/event"
	"alert-event-router/internal/model"
	"alert-event-router/internal/store"
)

type interleavedAuditStore struct {
	mu             sync.Mutex
	calls          int
	records        []auditWrite
	firstArrived   chan struct{}
	secondReceived chan struct{}
	releaseFirst   chan struct{}
}

type auditWrite struct {
	Call  int
	Entry model.AuditLog
}

func newInterleavedAuditStore() *interleavedAuditStore {
	return &interleavedAuditStore{
		firstArrived:   make(chan struct{}),
		secondReceived: make(chan struct{}),
		releaseFirst:   make(chan struct{}),
	}
}

func (s *interleavedAuditStore) InsertAudit(entry *model.AuditLog) (int64, error) {
	s.mu.Lock()
	s.calls++
	call := s.calls
	s.mu.Unlock()

	switch call {
	case 1:
		close(s.firstArrived)
		<-s.releaseFirst
	case 2:
		s.appendRecord(call, *entry)
		close(s.secondReceived)
		return int64(call), nil
	default:
		return 0, fmt.Errorf("unexpected audit write %d", call)
	}

	s.appendRecord(call, *entry)
	return int64(call), nil
}

func (s *interleavedAuditStore) appendRecord(call int, entry model.AuditLog) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.records = append(s.records, auditWrite{Call: call, Entry: entry})
}

func (s *interleavedAuditStore) snapshot() []auditWrite {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]auditWrite(nil), s.records...)
}

func TestConcurrentEventAckPreservesAuditOperatorAndReason(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "ack-concurrency.db")
	st, err := store.Open(dbPath)
	if err != nil {
		t.Fatalf("open temporary SQLite store: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	registry := delivery.NewRegistry(
		delivery.NewEmailSender(),
		delivery.NewSMSSender(),
		delivery.NewWebhookSender(),
	)
	seedAudit := audit.NewLogger(st)
	seedService := event.NewService(st, st, registry, seedAudit, 300)
	seedHandler := New(Deps{Store: st, Event: seedService, Audit: seedAudit, Registry: registry, Limiter: nil})

	eventBody, err := json.Marshal(map[string]any{
		"source":      "ack-concurrency-test",
		"level":       "ERROR",
		"title":       "existing event",
		"message":     "awaiting acknowledgement",
		"occurred_at": int64(1700000000),
		"tags":        map[string]string{"fixture": "concurrent-ack"},
	})
	if err != nil {
		t.Fatalf("marshal event request: %v", err)
	}
	seedRequest := httptest.NewRequest(http.MethodPost, "/api/v1/events", bytes.NewReader(eventBody))
	seedRequest.Header.Set("Content-Type", "application/json")
	seedResponse := httptest.NewRecorder()
	seedHandler.ServeHTTP(seedResponse, seedRequest)
	if seedResponse.Code != http.StatusCreated {
		t.Fatalf("create existing event: status=%d body=%s", seedResponse.Code, seedResponse.Body.String())
	}
	var created struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(seedResponse.Body.Bytes(), &created); err != nil {
		t.Fatalf("decode created event: %v; body=%s", err, seedResponse.Body.String())
	}
	if created.ID == 0 {
		t.Fatalf("create existing event returned invalid id: body=%s", seedResponse.Body.String())
	}

	auditStore := newInterleavedAuditStore()
	ackAudit := audit.NewLogger(auditStore)
	ackService := event.NewService(st, st, registry, ackAudit, 300)
	ackHandler := New(Deps{Store: st, Event: ackService, Audit: ackAudit, Registry: registry, Limiter: nil})

	type ackCase struct {
		name     string
		operator string
		reason   string
	}
	cases := []ackCase{
		{name: "first", operator: "alice", reason: "investigating"},
		{name: "second", operator: "bob", reason: "false-positive"},
	}
	requests := make([]*http.Request, len(cases))
	for i, tc := range cases {
		body, err := json.Marshal(map[string]string{
			"operator": tc.operator,
			"reason":   tc.reason,
		})
		if err != nil {
			t.Fatalf("marshal %s ack request: %v", tc.name, err)
		}
		requests[i] = httptest.NewRequest(
			http.MethodPost,
			"/api/v1/events/"+intToStr(created.ID)+"/ack",
			bytes.NewReader(body),
		)
		requests[i].Header.Set("Content-Type", "application/json")
	}

	type ackResult struct {
		name       string
		statusCode int
		body       string
	}
	results := make(chan ackResult, len(cases))
	var wg sync.WaitGroup
	var releaseOnce sync.Once
	releaseFirst := func() { releaseOnce.Do(func() { close(auditStore.releaseFirst) }) }
	defer func() {
		releaseFirst()
		wg.Wait()
	}()

	send := func(tc ackCase, request *http.Request) {
		defer wg.Done()
		recorder := httptest.NewRecorder()
		ackHandler.ServeHTTP(recorder, request)
		results <- ackResult{name: tc.name, statusCode: recorder.Code, body: recorder.Body.String()}
	}

	wg.Add(1)
	go send(cases[0], requests[0])
	select {
	case <-auditStore.firstArrived:
	case <-time.After(5 * time.Second):
		t.Fatal("first acknowledgement did not reach the audit store")
	}

	wg.Add(1)
	go send(cases[1], requests[1])
	select {
	case <-auditStore.secondReceived:
	case <-time.After(5 * time.Second):
		t.Fatal("second acknowledgement did not reach the audit store while the first was paused")
	}
	releaseFirst()
	wg.Wait()
	close(results)

	responses := make(map[string]ackResult, len(cases))
	for result := range results {
		responses[result.name] = result
	}
	for _, tc := range cases {
		response, ok := responses[tc.name]
		if !ok {
			t.Fatalf("missing %s HTTP response; responses=%+v audits=%+v", tc.name, responses, auditStore.snapshot())
		}
		if response.statusCode != http.StatusOK {
			t.Fatalf("%s HTTP response: status=%d body=%s; all responses=%+v audits=%+v", tc.name, response.statusCode, response.body, responses, auditStore.snapshot())
		}
		var body struct {
			ID       int64  `json:"id"`
			Acked    bool   `json:"acked"`
			Operator string `json:"operator"`
		}
		if err := json.Unmarshal([]byte(response.body), &body); err != nil {
			t.Fatalf("decode %s HTTP response: %v; response=%+v audits=%+v", tc.name, err, response, auditStore.snapshot())
		}
		if body.ID != created.ID || !body.Acked || body.Operator != tc.operator {
			t.Fatalf("%s HTTP response lost request identity: decoded=%+v raw=%s; all responses=%+v audits=%+v", tc.name, body, response.body, responses, auditStore.snapshot())
		}
	}

	records := auditStore.snapshot()
	if len(records) != 2 {
		t.Fatalf("expected exactly two acknowledgement audit writes, got %d; responses=%+v audits=%+v", len(records), responses, records)
	}
	wantByCall := map[int]ackCase{
		1: cases[0],
		2: cases[1],
	}
	seenCalls := make(map[int]int, len(records))
	for _, write := range records {
		want, ok := wantByCall[write.Call]
		if !ok || write.Entry.Operator != want.operator || write.Entry.Reason != want.reason {
			t.Fatalf("audit identity mismatch after forced interleaving; responses=%+v audits=%+v; want by write arrival=%+v", responses, records, wantByCall)
		}
		if write.Entry.EntityType != model.EntityEvent || write.Entry.EntityID != created.ID || write.Entry.Action != model.ActionAck {
			t.Fatalf("unexpected acknowledgement audit target; responses=%+v audits=%+v", responses, records)
		}
		seenCalls[write.Call]++
	}
	if seenCalls[1] != 1 || seenCalls[2] != 1 {
		t.Fatalf("each acknowledgement must produce one distinct audit write; responses=%+v audits=%+v counts=%v", responses, records, seenCalls)
	}
}
