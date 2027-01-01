package main

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"strings"
	"time"
)

// testTimeout stays under the 8 s the dashboard waits for an answer.
const testTimeout = 6 * time.Second

// broker is what the API needs of the core.
type broker interface {
	Get(ctx context.Context, path, authorization string) (int, []byte, error)
	Up() bool
}

type api struct {
	cfg     *Config
	manager *Manager
	core    broker
	started time.Time
	control *Control
	audit   *Audit
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	writeJSON(w, status, map[string]string{"code": code, "message": message})
}

func (a *api) fromCore(w http.ResponseWriter, r *http.Request, path string) (int, []byte, bool) {
	status, body, err := a.core.Get(r.Context(), path, "Bearer "+adminToken(a.cfg, time.Now()))
	if err != nil {
		writeError(w, 503, "broker_unavailable", "the broker is not answering")
		return 0, nil, false
	}
	return status, body, true
}

// stats is the broker's snapshot with the bridge numbers of this process.
func (a *api) stats(w http.ResponseWriter, r *http.Request) {
	status, body, ok := a.fromCore(w, r, "/api/stats")
	if !ok {
		return
	}
	stats := map[string]json.RawMessage{}
	if status != 200 || json.Unmarshal(body, &stats) != nil {
		writeError(w, 502, "broker_error", "the broker did not return its state")
		return
	}
	t, count, active := a.manager.Totals()
	for k, v := range map[string]any{
		"uptime_seconds": int64(time.Since(a.started).Seconds()),
		"bridges":        count, "active_bridges": active,
		"events": a.manager.events.Load(), "matched": t.matched, "forwarded": t.forwarded,
		"failed": t.failed, "bridge_dropped": t.dropped, "unsupported": t.unsupported,
	} {
		stats[k], _ = json.Marshal(v)
	}
	writeJSON(w, 200, stats)
}

func (a *api) client(w http.ResponseWriter, r *http.Request) {
	status, body, ok := a.fromCore(w, r, r.URL.EscapedPath())
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}

func readBridge(w http.ResponseWriter, r *http.Request) (BridgeConfig, bool) {
	var b BridgeConfig
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&b); err != nil {
		writeError(w, 400, "invalid_json", "send a JSON object with name, kind, url and target (topic is optional)")
		return b, false
	}
	if err := b.validate(); err != nil {
		writeError(w, 422, "invalid_bridge", err.Error())
		return b, false
	}
	return b, true
}

func (a *api) create(w http.ResponseWriter, r *http.Request) {
	b, ok := readBridge(w, r)
	if !ok {
		return
	}
	err := a.manager.Add(b)
	var se *saveError
	switch {
	case errors.Is(err, errNameTaken):
		writeError(w, 409, "name_taken", err.Error())
	case errors.As(err, &se):
		log.Printf("cannot save the configuration: %v", se.error)
		writeError(w, 500, "save_failed", "the configuration file could not be written")
	case err != nil:
		writeError(w, 422, "invalid_bridge", safeError(err, b))
	default:
		v, _ := a.manager.View(b.Name)
		writeJSON(w, 201, v)
	}
}

// test connects to the sink for real; nothing is saved.
func (a *api) test(w http.ResponseWriter, r *http.Request) {
	b, ok := readBridge(w, r)
	if !ok {
		return
	}
	conn, err := newConnector(b)
	if err != nil {
		writeError(w, 422, "invalid_bridge", safeError(err, b))
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
	defer cancel()
	began := time.Now()
	result := make(chan error, 1)
	go func() {
		defer conn.Close()
		result <- conn.Check(ctx)
	}()
	// Not every client library gives up when ctx does.
	select {
	case err = <-result:
	case <-ctx.Done():
		err = errors.New("timed out")
	}
	if err != nil {
		writeError(w, 502, "connection_failed", "Connection failed: "+safeError(err, b))
		return
	}
	writeJSON(w, 200, map[string]any{"valid": true, "endpoint": redactURL(b.URL), "latency_ms": time.Since(began).Milliseconds()})
}

func (a *api) remove(w http.ResponseWriter, r *http.Request) {
	if a.control != nil {
		a.control.rulesMu.Lock()
		defer a.control.rulesMu.Unlock()
		if rule, used := a.control.bridgeInUse(r.PathValue("name")); used {
			writeError(w, 409, "in_use", "rule "+rule+" routes to this bridge")
			return
		}
	}
	err := a.manager.Remove(r.PathValue("name"))
	switch {
	case errors.Is(err, errNotFound):
		writeError(w, 404, "not_found", err.Error())
	case err != nil:
		log.Printf("cannot save the configuration: %v", err)
		writeError(w, 500, "save_failed", "the configuration file could not be written")
	default:
		w.WriteHeader(204)
	}
}

// handler serves the API and, from web, the dashboard.
func (a *api) handler(web fs.FS) http.Handler {
	routes := http.NewServeMux()
	routes.HandleFunc("GET /api/health", func(w http.ResponseWriter, r *http.Request) {
		status := "ok"
		if !a.core.Up() {
			status = "degraded"
		}
		writeJSON(w, 200, map[string]string{"status": status})
	})
	routes.HandleFunc("GET /api/stats", a.guard(a.stats))
	routes.HandleFunc("GET /api/clients/{id}", a.guard(a.client))
	routes.HandleFunc("GET /api/bridges", a.guard(func(w http.ResponseWriter, r *http.Request) {
		views := a.manager.Views()
		if a.control != nil {
			views = a.control.withRoutes(views)
		}
		writeJSON(w, 200, views)
	}))
	routes.HandleFunc("POST /api/bridges", a.guard(a.create))
	routes.HandleFunc("POST /api/bridges/test", a.guard(a.test))
	routes.HandleFunc("DELETE /api/bridges/{name}", a.guard(a.remove))
	a.identityRoutes(routes)
	if a.control != nil {
		a.control.routes(routes, a.guard)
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
