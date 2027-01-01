package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"blood-mqtt/control/internal/auth"
)

// Core is what the API needs of the core.
type Core interface {
	Get(ctx context.Context, path, authorization string) (int, []byte, error)
	Up() bool
}

func (a *Server) fromCore(w http.ResponseWriter, r *http.Request, path string) (int, []byte, bool) {
	status, body, err := a.Core.Get(r.Context(), path, "Bearer "+auth.AdminToken(a.Config, time.Now()))
	if err != nil {
		writeError(w, 503, "broker_unavailable", "the broker is not answering")
		return 0, nil, false
	}
	return status, body, true
}

// stats is the broker's snapshot with the bridge numbers of this process.
func (a *Server) stats(w http.ResponseWriter, r *http.Request) {
	status, body, ok := a.fromCore(w, r, "/api/stats")
	if !ok {
		return
	}
	stats := map[string]json.RawMessage{}
	if status != 200 || json.Unmarshal(body, &stats) != nil {
		writeError(w, 502, "broker_error", "the broker did not return its state")
		return
	}
	t, count, active := a.Manager.Totals()
	for k, v := range map[string]any{
		"uptime_seconds": int64(time.Since(a.Started).Seconds()),
		"bridges":        count, "active_bridges": active,
		"events": a.Manager.Events.Load(), "matched": t.Matched, "forwarded": t.Forwarded,
		"failed": t.Failed, "bridge_dropped": t.Dropped, "unsupported": t.Unsupported,
	} {
		stats[k], _ = json.Marshal(v)
	}
	writeJSON(w, 200, stats)
}

func (a *Server) client(w http.ResponseWriter, r *http.Request) {
	status, body, ok := a.fromCore(w, r, r.URL.EscapedPath())
	if !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	w.Write(body)
}
