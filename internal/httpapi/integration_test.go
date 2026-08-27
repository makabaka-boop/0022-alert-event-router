package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/event"
	"alert-event-router/internal/store"
)

func newTestServer(t *testing.T) (*httptest.Server, *store.Store) {
	t.Helper()
	dir := t.TempDir()
	db := filepath.Join(dir, "test.db")
	st, err := store.Open(db)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(func() { st.Close(); os.Remove(db) })

	registry := delivery.NewRegistry(
		delivery.NewEmailSender(),
		delivery.NewSMSSender(),
		delivery.NewWebhookSender(),
	)
	al := audit.NewLogger(st)
	svc := event.NewService(st, st, registry, al, 300)
	handler := New(Deps{Store: st, Event: svc, Audit: al, Registry: registry, Limiter: nil})
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	return srv, st
}

func postJSON(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	b, _ := json.Marshal(body)
	resp, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		t.Fatalf("post: %v", err)
	}
	return resp
}

func TestHealthz(t *testing.T) {
	srv, _ := newTestServer(t)
	resp, err := http.Get(srv.URL + "/healthz")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200, got %d", resp.StatusCode)
	}
}

func TestEventIngestAndDedup(t *testing.T) {
	srv, _ := newTestServer(t)
	payload := map[string]any{
		"source": "app1", "level": "ERROR", "title": "disk full",
		"message": "disk", "occurred_at": 1700000000, "tags": map[string]string{"env": "prod"},
	}
	resp := postJSON(t, srv.URL+"/api/v1/events", payload)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	var first map[string]any
	json.NewDecoder(resp.Body).Decode(&first)
	resp.Body.Close()
	id := int64(first["id"].(float64))

	// duplicate
	resp2 := postJSON(t, srv.URL+"/api/v1/events", payload)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for duplicate, got %d", resp2.StatusCode)
	}
	var second map[string]any
	json.NewDecoder(resp2.Body).Decode(&second)
	resp2.Body.Close()
	if second["deduped"] != true {
		t.Fatal("expected deduped true")
	}
	if int64(second["id"].(float64)) != id {
		t.Fatal("expected same event id")
	}

	resp3, _ := http.Get(srv.URL + "/api/v1/events/" + intToStr(id))
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for detail, got %d", resp3.StatusCode)
	}
}

func TestInvalidEventRejected(t *testing.T) {
	srv, st := newTestServer(t)
	resp := postJSON(t, srv.URL+"/api/v1/events", map[string]any{"level": "ERROR", "occurred_at": 1700000000})
	if resp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400, got %d", resp.StatusCode)
	}
	var body ErrorBody
	json.NewDecoder(resp.Body).Decode(&body)
	resp.Body.Close()
	if body.Error.Code != CodeInvalidArgument {
		t.Fatalf("expected INVALID_ARGUMENT, got %s", body.Error.Code)
	}
	items, _, _ := st.ListEvents("", "", nil, nil, 1, 20)
	if len(items) != 0 {
		t.Fatal("expected no events persisted for invalid input")
	}
}

func TestRouteCreateAndMatch(t *testing.T) {
	srv, st := newTestServer(t)
	// create a webhook route to a non-listening port to force failure
	resp := postJSON(t, srv.URL+"/api/v1/routes", map[string]any{
		"name": "r1", "source_match": "*", "level_match": []string{"ERROR"},
		"tag_match": map[string]string{}, "channels": []map[string]any{
			{"type": "webhook", "config": map[string]string{"url": "http://127.0.0.1:1/hook"}},
		},
		"priority": 5, "enabled": true,
	})
	if resp.StatusCode != http.StatusCreated {
		var eb ErrorBody
		json.NewDecoder(resp.Body).Decode(&eb)
		t.Fatalf("expected 201 for route, got %d: %+v", resp.StatusCode, eb)
	}
	resp.Body.Close()

	// report an event that matches -> should produce a failed webhook delivery
	payload := map[string]any{
		"source": "app1", "level": "ERROR", "title": "t", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	}
	resp2 := postJSON(t, srv.URL+"/api/v1/events", payload)
	if resp2.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp2.StatusCode)
	}
	resp2.Body.Close()

	resp3, _ := http.Get(srv.URL + "/api/v1/deliveries")
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 for deliveries, got %d", resp3.StatusCode)
	}
	var dl struct {
		Items []map[string]any `json:"items"`
	}
	json.NewDecoder(resp3.Body).Decode(&dl)
	resp3.Body.Close()
	if len(dl.Items) == 0 {
		t.Fatal("expected at least one delivery")
	}
	found := false
	for _, d := range dl.Items {
		if d["status"] == "FAILED" && d["last_error"] != "" {
			found = true
		}
	}
	if !found {
		t.Fatal("expected a FAILED delivery with last_error recorded")
	}
	_ = st
}

func TestRouteNameConflict(t *testing.T) {
	srv, _ := newTestServer(t)
	route := map[string]any{
		"name": "dup", "source_match": "*", "level_match": []string{"ERROR"},
		"channels": []map[string]any{{"type": "email", "config": map[string]string{"to": "a@b.c"}}},
	}
	resp := postJSON(t, srv.URL+"/api/v1/routes", route)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	resp.Body.Close()
	resp2 := postJSON(t, srv.URL+"/api/v1/routes", route)
	if resp2.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409, got %d", resp2.StatusCode)
	}
	resp2.Body.Close()
}

func TestRouteConflictRejected(t *testing.T) {
	srv, _ := newTestServer(t)
	resp := postJSON(t, srv.URL+"/api/v1/routes", map[string]any{
		"name": "bad", "source_match": "*", "level_match": []string{},
		"channels": []map[string]any{{"type": "email", "config": map[string]string{"to": "a@b.c"}}},
	})
	if resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422, got %d", resp.StatusCode)
	}
	resp.Body.Close()
}

func intToStr(n int64) string {
	if n == 0 {
		return "0"
	}
	neg := n < 0
	if neg {
		n = -n
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	if neg {
		i--
		b[i] = '-'
	}
	return string(b[i:])
}

func doReq(t *testing.T, method, url string, body any) *http.Response {
	t.Helper()
	var rd io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, url, rd)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, url, err)
	}
	return resp
}

func TestRouteUpdateAndDeleteDisable(t *testing.T) {
	srv, _ := newTestServer(t)
	route := map[string]any{
		"name": "r-update", "source_match": "*", "level_match": []string{"ERROR"},
		"channels": []map[string]any{{"type": "webhook", "config": map[string]string{"url": "http://127.0.0.1:1/x"}}},
		"priority": 1, "enabled": true,
	}
	resp := postJSON(t, srv.URL+"/api/v1/routes", route)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201, got %d", resp.StatusCode)
	}
	var created map[string]any
	json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	id := int64(created["id"].(float64))

	// Update the route name and disable it.
	upd := map[string]any{
		"name": "r-update-2", "source_match": "*", "level_match": []string{"ERROR", "CRITICAL"},
		"channels": []map[string]any{{"type": "webhook", "config": map[string]string{"url": "http://127.0.0.1:1/x"}}},
		"priority": 2, "enabled": false,
	}
	resp2 := doReq(t, http.MethodPut, srv.URL+"/api/v1/routes/"+intToStr(id), upd)
	if resp2.StatusCode != http.StatusOK {
		var eb ErrorBody
		json.NewDecoder(resp2.Body).Decode(&eb)
		t.Fatalf("expected 200 on update, got %d: %+v", resp2.StatusCode, eb)
	}
	var updated map[string]any
	json.NewDecoder(resp2.Body).Decode(&updated)
	resp2.Body.Close()
	if updated["name"] != "r-update-2" || updated["enabled"] != false {
		t.Fatalf("update not applied: %+v", updated)
	}

	// Delete without deliveries should physically delete.
	resp3 := doReq(t, http.MethodDelete, srv.URL+"/api/v1/routes/"+intToStr(id), nil)
	if resp3.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete, got %d", resp3.StatusCode)
	}
	var delResult map[string]any
	json.NewDecoder(resp3.Body).Decode(&delResult)
	resp3.Body.Close()
	if delResult["deleted"] != true {
		t.Fatalf("expected deleted true, got %+v", delResult)
	}
}

func TestRouteDeleteWithDeliveriesDisables(t *testing.T) {
	srv, _ := newTestServer(t)
	route := map[string]any{
		"name": "r-ref", "source_match": "*", "level_match": []string{"ERROR"},
		"channels": []map[string]any{{"type": "webhook", "config": map[string]string{"url": "http://127.0.0.1:1/x"}}},
		"priority": 1, "enabled": true,
	}
	resp := postJSON(t, srv.URL+"/api/v1/routes", route)
	var created map[string]any
	json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	id := int64(created["id"].(float64))

	// Report a matching event to produce a delivery referencing the route.
	postJSON(t, srv.URL+"/api/v1/events", map[string]any{
		"source": "app1", "level": "ERROR", "title": "t", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	})

	resp2 := doReq(t, http.MethodDelete, srv.URL+"/api/v1/routes/"+intToStr(id), nil)
	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on delete-with-ref, got %d", resp2.StatusCode)
	}
	var result map[string]any
	json.NewDecoder(resp2.Body).Decode(&result)
	resp2.Body.Close()
	if result["disabled"] != true {
		t.Fatalf("expected disabled true, got %+v", result)
	}
	if result["deleted"] != false {
		t.Fatalf("expected deleted false, got %+v", result)
	}
}

func TestEventAckAssignNote(t *testing.T) {
	srv, st := newTestServer(t)
	resp := postJSON(t, srv.URL+"/api/v1/events", map[string]any{
		"source": "app1", "level": "ERROR", "title": "t", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	})
	var created map[string]any
	json.NewDecoder(resp.Body).Decode(&created)
	resp.Body.Close()
	id := int64(created["id"].(float64))

	base := srv.URL + "/api/v1/events/" + intToStr(id)
	if r := doReq(t, http.MethodPost, base+"/ack", map[string]any{"operator": "alice", "reason": "known"}); r.StatusCode != http.StatusOK {
		t.Fatalf("ack expected 200, got %d", r.StatusCode)
	}
	if r := doReq(t, http.MethodPost, base+"/assign", map[string]any{"operator": "alice", "assignee": "bob"}); r.StatusCode != http.StatusOK {
		t.Fatalf("assign expected 200, got %d", r.StatusCode)
	}
	if r := doReq(t, http.MethodPost, base+"/note", map[string]any{"operator": "alice", "note": "watching"}); r.StatusCode != http.StatusOK {
		t.Fatalf("note expected 200, got %d", r.StatusCode)
	}
	audits, _ := st.ListAuditByEntity("event", id)
	if len(audits) < 3 {
		t.Fatalf("expected at least 3 audit records (create+ack+assign+note), got %d", len(audits))
	}
}

func TestEventNotePersistsAuditForLongBody(t *testing.T) {
	srv, st := newTestServer(t)
	resp := postJSON(t, srv.URL+"/api/v1/events", map[string]any{
		"source": "app1", "level": "ERROR", "title": "long note audit", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	})
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create event expected 201, got %d", resp.StatusCode)
	}
	var created map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatalf("decode create event response: %v", err)
	}
	idValue, ok := created["id"].(float64)
	if !ok {
		t.Fatalf("create event response missing numeric id: %+v", created)
	}
	id := int64(idValue)
	noteURL := srv.URL + "/api/v1/events/" + intToStr(id) + "/note"

	assertNote := func(t *testing.T, note string) {
		t.Helper()
		requestBody := map[string]any{"operator": "alice", "note": note}
		noteResp := doReq(t, http.MethodPost, noteURL, requestBody)
		defer noteResp.Body.Close()
		if noteResp.StatusCode != http.StatusOK {
			var apiErr ErrorBody
			if err := json.NewDecoder(noteResp.Body).Decode(&apiErr); err != nil {
				t.Fatalf("note expected 200, got %d and undecodable error response: %v", noteResp.StatusCode, err)
			}
			t.Fatalf("note expected 200, got %d: %+v", noteResp.StatusCode, apiErr)
		}
		var result map[string]any
		if err := json.NewDecoder(noteResp.Body).Decode(&result); err != nil {
			t.Fatalf("decode note response: %v", err)
		}
		if result["noted"] != true {
			t.Fatalf("note response expected noted=true, got %+v", result)
		}

		audits, err := st.ListAuditByEntity("event", id)
		if err != nil {
			t.Fatalf("query event audit records: %v", err)
		}
		for _, entry := range audits {
			if entry.Action != "NOTE" || entry.Reason != note {
				continue
			}
			var after struct {
				Note   string `json:"note"`
				NoteBy string `json:"note_by"`
			}
			if err := json.Unmarshal([]byte(entry.After), &after); err != nil {
				t.Fatalf("decode NOTE audit after snapshot: %v", err)
			}
			if after.Note != note || after.NoteBy != "alice" {
				t.Fatalf("NOTE audit snapshot mismatch: note length=%d note_by=%q", len(after.Note), after.NoteBy)
			}
			return
		}
		t.Fatalf("HTTP 200 with noted=true must leave a queryable NOTE audit for note length %d; audits=%+v", len(note), audits)
	}

	t.Run("short note", func(t *testing.T) {
		assertNote(t, "watching")
	})
	t.Run("body over four KiB", func(t *testing.T) {
		assertNote(t, strings.Repeat("L", 5<<10))
	})
}

func TestStatsEndpoint(t *testing.T) {
	srv, _ := newTestServer(t)
	postJSON(t, srv.URL+"/api/v1/events", map[string]any{
		"source": "app1", "level": "ERROR", "title": "t", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	})
	resp, err := http.Get(srv.URL + "/api/v1/stats")
	if err != nil {
		t.Fatalf("get stats: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 from stats, got %d", resp.StatusCode)
	}
	var body map[string]any
	json.NewDecoder(resp.Body).Decode(&body)
	if _, ok := body["summary"]; !ok {
		t.Fatalf("expected summary in stats response: %+v", body)
	}
}

func TestManualRetry(t *testing.T) {
	srv, _ := newTestServer(t)
	// Route to a dead webhook to produce a FAILED delivery.
	postJSON(t, srv.URL+"/api/v1/routes", map[string]any{
		"name": "r-retry", "source_match": "*", "level_match": []string{"ERROR"},
		"channels": []map[string]any{{"type": "webhook", "config": map[string]string{"url": "http://127.0.0.1:1/x"}}},
		"priority": 1, "enabled": true,
	})
	postJSON(t, srv.URL+"/api/v1/events", map[string]any{
		"source": "app1", "level": "ERROR", "title": "t", "message": "m",
		"occurred_at": 1700000000, "tags": map[string]string{},
	})
	resp, _ := http.Get(srv.URL + "/api/v1/deliveries")
	var dl struct {
		Items []map[string]any `json:"items"`
	}
	json.NewDecoder(resp.Body).Decode(&dl)
	resp.Body.Close()
	if len(dl.Items) == 0 {
		t.Fatal("expected at least one delivery")
	}
	did := int64(dl.Items[0]["id"].(float64))
	r := doReq(t, http.MethodPost, srv.URL+"/api/v1/deliveries/"+intToStr(did)+"/retry", map[string]any{"operator": "alice", "reason": "manual"})
	if r.StatusCode != http.StatusOK {
		var eb ErrorBody
		json.NewDecoder(r.Body).Decode(&eb)
		t.Fatalf("retry expected 200, got %d: %+v", r.StatusCode, eb)
	}
	r.Body.Close()
}
