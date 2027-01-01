// Package api is the REST API and dashboard server.
package api

import (
	"io/fs"
	"net/http"
	"strings"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/observability"
)

// Server answers the HTTP API.
type Server struct {
	Config  *config.Config
	Manager *connectors.Manager
	Core    Core
	Started time.Time
	Control *control.Plane
	Audit   *observability.Audit
}

// Handler serves the API and, from web, the dashboard.
func (a *Server) Handler(web fs.FS) http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		status := "ok"
		if !a.Core.Up() {
			status = "degraded"
		}
		writeJSON(w, 200, map[string]string{"status": status})
	})
	routes.HandleFunc("GET /api/stats", a.guard(a.stats))
	routes.HandleFunc("GET /api/clients/{id}", a.guard(a.client))
	routes.HandleFunc("GET /api/bridges", a.guard(func(w http.ResponseWriter, r *http.Request) {
		views := a.Manager.Views()
		if a.Control != nil {
			views = a.Control.WithRoutes(views)
		}
		writeJSON(w, 200, views)
	}))
	routes.HandleFunc("POST /api/bridges", a.guard(a.create))
	routes.HandleFunc("POST /api/bridges/test", a.guard(a.test))
	routes.HandleFunc("DELETE /api/bridges/{name}", a.guard(a.remove))
	a.identityRoutes(routes)
	if a.Control != nil {
		a.controlRoutes(routes)
	}
	routes.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, 404, "not_found", "there is no such route")
	})
	routes.Handle("/", http.FileServerFS(web))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		if strings.HasPrefix(r.URL.Path, "/api/") {
			// Any origin is safe: the page sends the token itself, there are no cookies.
			h := w.Header()
			h.Set("Access-Control-Allow-Origin", "*")
			h.Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
			h.Set("Access-Control-Allow-Methods", "GET, POST, PUT, DELETE, OPTIONS")
			h.Set("Cache-Control", "no-store")
			if r.Method == http.MethodOptions {
				w.WriteHeader(204)
				return
			}
		}
		routes.ServeHTTP(w, r)
	})
}

// controlRoutes adds everything the control plane serves.
func (a *Server) controlRoutes(mux *http.ServeMux) {
	handle := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, a.guard(h)) }
	list := func(pattern string, get func() any) {
		handle("GET "+pattern, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, get()) })
	}

	a.monitorRoutes(handle)
	a.otelRoutes(handle)
	a.gatewayRoutes(handle)
	a.ruleRoutes(handle, list)
	a.schemaRoutes(handle, list)
	a.messageRoutes(handle, list)
	a.accessRoutes(handle, list)
}
