package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/event"
	"alert-event-router/internal/model"
	"alert-event-router/internal/store"
)

type eventHandler struct {
	svc   *event.Service
	store eventStore
	audit *audit.Logger
}

// eventStore exposes the queries the event handler needs.
type eventStore interface {
	GetEvent(int64) (*model.Event, error)
	ListEvents(source, level string, from, to *int64, page, pageSize int) ([]model.Event, int, error)
	ListDeliveriesByEvent(int64) ([]model.Delivery, error)
	ListAuditByEntity(string, int64) ([]model.AuditLog, error)
}

func (h *eventHandler) create(w http.ResponseWriter, r *http.Request) {
	in, err := decodeEventInput(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	raw := event.Raw(in)
	res, err := h.svc.Ingest(in, raw)
	if err != nil {
		h.mapIngestError(w, err)
		return
	}
	writeCreateResponse(w, res)
}

func decodeEventInput(r *http.Request) (*event.Input, error) {
	var in event.Input
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(&in); err != nil {
		return nil, err
	}
	return &in, nil
}

func writeCreateResponse(w http.ResponseWriter, res *event.IngestResult) {
	if res.Deduped {
		Ok(w, res)
		return
	}
	Created(w, res)
}

func (h *eventHandler) mapIngestError(w http.ResponseWriter, err error) {
	var verr *event.ValidationError
	if errors.As(err, &verr) {
		fields := make([]FieldError, 0, len(verr.Fields))
		for _, f := range verr.Fields {
			fields = append(fields, FieldError{Field: f.Field, Reason: f.Reason})
		}
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "validation failed", fields)
		return
	}
	WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
}

func (h *eventHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	source := q.Get("source")
	level := q.Get("level")
	page := parseIntDefault(q.Get("page"), 1)
	pageSize := parseIntDefault(q.Get("page_size"), 20)
	var from, to *int64
	if v := q.Get("from"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			from = &n
		}
	}
	if v := q.Get("to"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			to = &n
		}
	}
	items, total, err := h.store.ListEvents(source, level, from, to, page, pageSize)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}

func (h *eventHandler) get(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	ev, err := h.store.GetEvent(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "event not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	deliveries, err := h.store.ListDeliveriesByEvent(id)
	if err != nil {
		deliveries = []model.Delivery{}
	}
	audits, err := h.store.ListAuditByEntity(model.EntityEvent, id)
	if err != nil {
		audits = []model.AuditLog{}
	}
	Ok(w, map[string]any{"event": ev, "deliveries": deliveries, "audit_logs": audits})
}

func pathID(r *http.Request) (int64, error) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) == 0 {
		return 0, errors.New("empty path")
	}
	return strconv.ParseInt(parts[len(parts)-1], 10, 64)
}

// pathActionID extracts the entity id that precedes a trailing action segment
// such as /ack, /assign, /note or /retry.
func pathActionID(r *http.Request) (int64, error) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	if len(parts) < 2 {
		return 0, errors.New("missing id")
	}
	return strconv.ParseInt(parts[len(parts)-2], 10, 64)
}

func parseIntDefault(s string, def int) int {
	if s == "" {
		return def
	}
	n, err := strconv.Atoi(s)
	if err != nil || n < 1 {
		return def
	}
	return n
}
