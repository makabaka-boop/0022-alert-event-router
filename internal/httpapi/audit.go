package httpapi

import (
	"net/http"
	"strconv"

	"alert-event-router/internal/model"
)

// auditHandler serves the global audit log list.
type auditHandler struct {
	store auditStore
}

type auditStore interface {
	ListAudits(entityType string, entityID *int64, page, pageSize int) ([]model.AuditLog, int, error)
}

// list handles GET /api/v1/audits with optional entity_type and entity_id.
func (h *auditHandler) list(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	entityType := q.Get("entity_type")
	var entityID *int64
	if v := q.Get("entity_id"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil {
			entityID = &n
		}
	}
	page := parseIntDefault(q.Get("page"), 1)
	pageSize := parseIntDefault(q.Get("page_size"), 20)
	items, total, err := h.store.ListAudits(entityType, entityID, page, pageSize)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"items": items, "total": total, "page": page, "page_size": pageSize})
}
