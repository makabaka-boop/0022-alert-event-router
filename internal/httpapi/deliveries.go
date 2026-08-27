package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/model"
	"alert-event-router/internal/ratelimit"
	"alert-event-router/internal/store"
)

type deliveryHandler struct {
	store    deliveryStore
	registry *delivery.Registry
	limiter  *ratelimit.Registry
	audit    *audit.Logger
}

type deliveryStore interface {
	ListDeliveries(eventID *int64, channel, status string, page, pageSize int) ([]model.Delivery, int, error)
	GetDelivery(int64) (*model.Delivery, error)
	GetEvent(int64) (*model.Event, error)
	ResetDeliveryForRetry(int64, int, time.Time) error
	ListAuditByEntity(string, int64) ([]model.AuditLog, error)
}

func (h *deliveryHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	channel := q.Get("channel")
	status := q.Get("status")
	page := parseIntDefault(q.Get("page"), 1)
	pageSize := parseIntDefault(q.Get("page_size"), 20)
	var eventID *int64
	if v := q.Get("event_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			eventID = &n
		}
	}
	items, total, err := h.store.ListDeliveries(eventID, channel, status, page, pageSize)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}

// retry handles POST /api/v1/deliveries/{id}/retry: a human forces a retry of
// a failed delivery. It resets the delivery into RETRYING with a short
// backoff and writes a RETRY audit entry.
func (h *deliveryHandler) retry(w http.ResponseWriter, r *http.Request) {
	id, err := pathActionID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	var req model.RetryRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	d, err := h.store.GetDelivery(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "delivery not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	if !model.IsRetryable(d.Status) {
		WriteError(w, http.StatusConflict, CodeConflict, "delivery is not in a retryable state", nil)
		return
	}
	next := time.Now().UTC().Add(2 * time.Second)
	if err := h.store.ResetDeliveryForRetry(id, d.Attempts, next); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	// Record audit for the manual retry action.
	before := map[string]any{"status": d.Status, "attempts": d.Attempts}
	after := map[string]any{"status": model.DeliveryRetrying, "next_retry_at": next}
	if h.audit != nil {
		_ = h.audit.Record(model.EntityDelivery, id, model.ActionRetry, req.Operator, req.Reason, before, after)
	}
	Ok(w, map[string]any{"id": id, "retrying": true, "next_retry_at": next})
}
