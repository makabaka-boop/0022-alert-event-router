package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/model"
	"alert-event-router/internal/rule"
	"alert-event-router/internal/store"
)

type routeHandler struct {
	store storeAPI
	audit *audit.Logger
}

type storeAPI interface {
	InsertRoute(*model.Route) (int64, error)
	GetRoute(int64) (*model.Route, error)
	ListRoutes(*bool) ([]model.Route, error)
	FindRouteByName(string) (*model.Route, error)
	RouteHasDeliveries(int64) (bool, error)
	SetRouteEnabled(int64, bool) error
	UpdateRoute(*model.Route) error
	DeleteRoute(int64) error
}

type routeInput struct {
	Name        string                `json:"name"`
	Priority    int                   `json:"priority"`
	Enabled     *bool                 `json:"enabled"`
	SourceMatch string                `json:"source_match"`
	LevelMatch  []string              `json:"level_match"`
	TagMatch    map[string]string     `json:"tag_match"`
	Channels    []model.ChannelConfig `json:"channels"`
}

func (h *routeHandler) create(w http.ResponseWriter, r *http.Request) {
	var in routeInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	rt := &model.Route{
		Name:        in.Name,
		Priority:    in.Priority,
		Enabled:     in.Enabled == nil || *in.Enabled,
		SourceMatch: in.SourceMatch,
		LevelMatch:  in.LevelMatch,
		TagMatch:    in.TagMatch,
		Channels:    in.Channels,
		CreatedAt:   time.Now().UTC(),
		UpdatedAt:   time.Now().UTC(),
	}
	if rt.TagMatch == nil {
		rt.TagMatch = map[string]string{}
	}
	if err := rule.Validate(rt); err != nil {
		WriteError(w, http.StatusUnprocessableEntity, CodeRuleConflict, err.Error(), nil)
		return
	}
	if _, err := h.store.FindRouteByName(rt.Name); err == nil {
		WriteError(w, http.StatusConflict, CodeConflict, "route name already exists", nil)
		return
	} else if !errors.Is(err, store.ErrNotFound) {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	id, err := h.store.InsertRoute(rt)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	rt.ID = id
	h.audit.Record(model.EntityRoute, id, model.ActionCreate, "system", "route created", nil, rt)
	Created(w, rt)
}

func (h *routeHandler) list(w http.ResponseWriter, r *http.Request) {
	enabledStr := r.URL.Query().Get("enabled")
	var enabled *bool
	if enabledStr == "true" {
		b := true
		enabled = &b
	} else if enabledStr == "false" {
		b := false
		enabled = &b
	}
	routes, err := h.store.ListRoutes(enabled)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	Ok(w, map[string]any{"items": routes, "total": len(routes)})
}

// update handles PUT /api/v1/routes/{id}: full update with audit and conflict
// validation, returning 409 on name clash and 422 on contradictory conditions.
func (h *routeHandler) update(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	existing, err := h.store.GetRoute(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "route not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	var in routeInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid JSON body", nil)
		return
	}
	rt := &model.Route{
		ID:          id,
		Name:        in.Name,
		Priority:    in.Priority,
		Enabled:     in.Enabled == nil || *in.Enabled,
		SourceMatch: in.SourceMatch,
		LevelMatch:  in.LevelMatch,
		TagMatch:    in.TagMatch,
		Channels:    in.Channels,
		CreatedAt:   existing.CreatedAt,
		UpdatedAt:   time.Now().UTC(),
	}
	if rt.TagMatch == nil {
		rt.TagMatch = map[string]string{}
	}
	if err := rule.Validate(rt); err != nil {
		WriteError(w, http.StatusUnprocessableEntity, CodeRuleConflict, err.Error(), nil)
		return
	}
	if rt.Name != existing.Name {
		if _, err := h.store.FindRouteByName(rt.Name); err == nil {
			WriteError(w, http.StatusConflict, CodeConflict, "route name already exists", nil)
			return
		} else if !errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
			return
		}
	}
	if err := h.store.UpdateRoute(rt); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	h.audit.Record(model.EntityRoute, id, model.ActionUpdate, "system", "route updated", existing, rt)
	Ok(w, rt)
}

// delete handles DELETE /api/v1/routes/{id}. When the route is referenced by
// historical deliveries it is disabled instead of physically deleted, keeping
// the delivery lineage traceable.
func (h *routeHandler) delete(w http.ResponseWriter, r *http.Request) {
	id, err := pathID(r)
	if err != nil {
		WriteError(w, http.StatusBadRequest, CodeInvalidArgument, "invalid id", nil)
		return
	}
	existing, err := h.store.GetRoute(id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			WriteError(w, http.StatusNotFound, CodeNotFound, "route not found", nil)
			return
		}
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	hasDeliveries, err := h.store.RouteHasDeliveries(id)
	if err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	if hasDeliveries {
		if err := h.store.SetRouteEnabled(id, false); err != nil {
			WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
			return
		}
		rt := existing
		rt.Enabled = false
		h.audit.Record(model.EntityRoute, id, model.ActionDelete, "system", "route disabled (referenced by deliveries)", existing, rt)
		Ok(w, map[string]any{"id": id, "deleted": false, "disabled": true, "message": "route referenced by deliveries; disabled instead of deleted"})
		return
	}
	if err := h.store.DeleteRoute(id); err != nil {
		WriteError(w, http.StatusInternalServerError, CodeInternal, err.Error(), nil)
		return
	}
	h.audit.Record(model.EntityRoute, id, model.ActionDelete, "system", "route deleted", existing, nil)
	Ok(w, map[string]any{"id": id, "deleted": true})
}
