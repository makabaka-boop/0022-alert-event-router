// Package httpapi registers HTTP routes, middlewares, error mapping and unified responses.
package httpapi

import (
	"net/http"
	"strings"

	"alert-event-router/internal/audit"
	"alert-event-router/internal/delivery"
	"alert-event-router/internal/event"
	"alert-event-router/internal/ratelimit"
	"alert-event-router/internal/store"
)

// Deps wires the handlers to their dependencies.
type Deps struct {
	Store    *store.Store
	Event    *event.Service
	Audit    *audit.Logger
	Registry *delivery.Registry
	Limiter  *ratelimit.Registry
}

// New builds the HTTP handler with all routes registered.
func New(d Deps) http.Handler {
	mux := http.NewServeMux()

	eh := &eventHandler{svc: d.Event, store: d.Store, audit: d.Audit}
	rh := &routeHandler{store: d.Store, audit: d.Audit}
	dh := &deliveryHandler{store: d.Store, registry: d.Registry, limiter: d.Limiter, audit: d.Audit}
	ah := &auditHandler{store: d.Store}
	sh := &statHandler{store: d.Store}

	mux.HandleFunc("/healthz", healthzHandler(d.Store))
	mux.HandleFunc("/api/v1/events", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			eh.create(w, r)
		case http.MethodGet:
			eh.list(w, r)
		default:
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
		}
	})
	mux.HandleFunc("/api/v1/events/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			eh.get(w, r)
		case http.MethodPost:
			if strings.HasSuffix(r.URL.Path, "/ack") {
				eh.ack(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/assign") {
				eh.assign(w, r)
				return
			}
			if strings.HasSuffix(r.URL.Path, "/note") {
				eh.note(w, r)
				return
			}
			WriteError(w, http.StatusNotFound, CodeNotFound, "no such action", nil)
		default:
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
		}
	})
	mux.HandleFunc("/api/v1/routes", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPost:
			rh.create(w, r)
		case http.MethodGet:
			rh.list(w, r)
		default:
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
		}
	})
	mux.HandleFunc("/api/v1/routes/", func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodPut:
			rh.update(w, r)
		case http.MethodDelete:
			rh.delete(w, r)
		default:
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
		}
	})
	mux.HandleFunc("/api/v1/deliveries", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
			return
		}
		dh.list(w, r)
	})
	mux.HandleFunc("/api/v1/deliveries/", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
			return
		}
		dh.retry(w, r)
	})
	mux.HandleFunc("/api/v1/stats", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
			return
		}
		sh.summary(w, r)
	})
	mux.HandleFunc("/api/v1/audits", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteError(w, http.StatusMethodNotAllowed, CodeInvalidArgument, "method not allowed", nil)
			return
		}
		ah.list(w, r)
	})

	handler := corsMiddleware(mux)
	if d.Limiter == nil {
		return handler
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer d.Limiter.Close()
		handler.ServeHTTP(w, r)
	})
}

func healthzHandler(s *store.Store) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := s.Ping(); err != nil {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"status":"error","db":"down"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"ok","db":"ok"}`))
	}
}

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}
