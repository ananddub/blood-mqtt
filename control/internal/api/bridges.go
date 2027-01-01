package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

// testTimeout stays under the 8 s the dashboard waits for an answer.
const testTimeout = 6 * time.Second

func readBridge(w http.ResponseWriter, r *http.Request) (config.Bridge, bool) {
	var b config.Bridge
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10))
	if err := dec.Decode(&b); err != nil {
		writeError(w, 400, "invalid_json", "send a JSON object with name, kind, url and target (topic is optional)")
		return b, false
	}
	if err := b.Validate(); err != nil {
		writeError(w, 422, "invalid_bridge", err.Error())
		return b, false
	}
	return b, true
}

func (a *Server) create(w http.ResponseWriter, r *http.Request) {
	b, ok := readBridge(w, r)
	if !ok {
		return
	}
	err := a.Manager.Add(b)
	var se *types.SaveError
	switch {
	case errors.Is(err, connectors.ErrNameTaken):
		writeError(w, 409, "name_taken", err.Error())
	case errors.As(err, &se):
		log.Printf("cannot save the configuration: %v", se.Err)
		writeError(w, 500, "save_failed", "the configuration file could not be written")
	case err != nil:
		writeError(w, 422, "invalid_bridge", redact.Error(err, b.URL, b.Headers))
	default:
		v, _ := a.Manager.View(b.Name)
		writeJSON(w, 201, v)
	}
}

// test connects to the sink for real; nothing is saved.
func (a *Server) test(w http.ResponseWriter, r *http.Request) {
	b, ok := readBridge(w, r)
	if !ok {
		return
	}
	conn, err := connectors.New(b)
	if err != nil {
		writeError(w, 422, "invalid_bridge", redact.Error(err, b.URL, b.Headers))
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
		writeError(w, 502, "connection_failed", "Connection failed: "+redact.Error(err, b.URL, b.Headers))
		return
	}
	writeJSON(w, 200, map[string]any{"valid": true, "endpoint": redact.URL(b.URL), "latency_ms": time.Since(began).Milliseconds()})
}

func (a *Server) remove(w http.ResponseWriter, r *http.Request) {
	if a.Control != nil {
		a.Control.RulesMu.Lock()
		defer a.Control.RulesMu.Unlock()
		if rule, used := a.Control.BridgeInUse(r.PathValue("name")); used {
			writeError(w, 409, "in_use", "rule "+rule+" routes to this bridge")
			return
		}
	}
	err := a.Manager.Remove(r.PathValue("name"))
	switch {
	case errors.Is(err, connectors.ErrNotFound):
		writeError(w, 404, "not_found", err.Error())
	case err != nil:
		log.Printf("cannot save the configuration: %v", err)
		writeError(w, 500, "save_failed", "the configuration file could not be written")
	default:
		w.WriteHeader(204)
	}
}
