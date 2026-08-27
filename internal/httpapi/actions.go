package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"alert-event-router/internal/model"
	"alert-event-router/internal/store"
)

// ack handles POST /api/v1/events/{id}/ack: a human acknowledges an alert.
// It records an ACK audit entry with a before snapshot of the event.
func (h *eventHandler) ack(w http.ResponseWriter, r *http.Request) {
	id, err := pathActionID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	var req model.EventAckRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	ev, err := h.store.GetEvent(id)
	if err != nil {
		h.writeEventNotFound(w, err)
		return
	}
	after := map[string]any{
		"status":   ev.Status,
		"acked_by": req.Operator,
		"reason":   req.Reason,
	}
	commitAudit, err := h.audit.PrepareRecord(model.EntityEvent, id, model.ActionAck, req.Operator, req.Reason, ev, after)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"id": id, "acked": true, "operator": req.Operator})
	if err := commitAudit(); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
}

// assign handles POST /api/v1/events/{id}/assign: a human assigns the event.
func (h *eventHandler) assign(w http.ResponseWriter, r *http.Request) {
	id, err := pathActionID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	var req model.EventAssignRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	if req.Assignee == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "assignee is required", []FieldError{{Field: "assignee", Reason: "must not be empty"}})
		return
	}
	ev, err := h.store.GetEvent(id)
	if err != nil {
		h.writeEventNotFound(w, err)
		return
	}
	after := map[string]any{
		"status":      ev.Status,
		"assignee":    req.Assignee,
		"assigned_by": req.Operator,
		"reason":      req.Reason,
	}
	if err := h.audit.Record(model.EntityEvent, id, model.ActionAssign, req.Operator, req.Reason, ev, after); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"id": id, "assigned": true, "assignee": req.Assignee})
}

// note handles POST /api/v1/events/{id}/note: a human adds a note.
func (h *eventHandler) note(w http.ResponseWriter, r *http.Request) {
	id, err := pathActionID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	var req model.EventNoteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	if req.Note == "" {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "note is required", []FieldError{{Field: "note", Reason: "must not be empty"}})
		return
	}
	ev, err := h.store.GetEvent(id)
	if err != nil {
		h.writeEventNotFound(w, err)
		return
	}
	after := map[string]any{
		"status":  ev.Status,
		"note":    req.Note,
		"note_by": req.Operator,
	}
	if err := h.audit.Record(model.EntityEvent, id, model.ActionNote, req.Operator, req.Note, ev, after); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"id": id, "noted": true})
}

func (h *eventHandler) writeEventNotFound(w http.ResponseWriter, err error) {
	if errors.Is(err, store.ErrNotFound) {
		WriteError(w, http.StatusNotFound, CodeNotFound, "event not found", nil)
		return
	}
	WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
}
