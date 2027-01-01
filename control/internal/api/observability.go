package api

import (
	"errors"
	"net/http"
	"strconv"

	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

func (a *Server) otelRoutes(handle func(string, http.HandlerFunc)) {
	c := a.Control
	view := func() any {
		return map[string]any{"config": observability.PublicOTel(c.OTel.Config()), "status": c.OTel.Status()}
	}
	handle("GET /api/otel", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, view()) })
	handle("PUT /api/otel", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[observability.OTelConfig](w, r)
		if !ok {
			return
		}
		old := c.OTel.Config()
		for k, v := range next.Headers {
			// A stored header is sent on only to the endpoint it was given for.
			if v == types.Hidden && next.Endpoint == old.Endpoint {
				next.Headers[k] = old.Headers[k]
			} else if v == types.Hidden {
				fail(w, errors.New("type the header values again for a new endpoint"))
				return
			}
		}
		if err := next.Validate(); err != nil {
			fail(w, err)
			return
		}
		if a.update(w, 200, func(s *store.State) error { s.OTel = next; return nil }, func() { c.OTel.Configure(next) }) {
			writeJSON(w, 200, view())
		}
	})
}

func (a *Server) monitorRoutes(handle func(string, http.HandlerFunc)) {
	mo := a.Control.Monitor
	handle("GET /api/traces", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, mo.Tracer.List()) })
	handle("POST /api/traces", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct {
			ClientID string `json:"client_id"`
			Topic    string `json:"topic"`
		}](w, r)
		if !ok {
			return
		}
		t, err := mo.Tracer.Start(in.ClientID, in.Topic)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 201, t)
	})
	handle("GET /api/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		entries, ok := mo.Tracer.Entries(r.PathValue("id"), after)
		if !ok {
			fail(w, notFound("trace"))
			return
		}
		writeJSON(w, 200, entries)
	})
	handle("DELETE /api/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !mo.Tracer.Stop(r.PathValue("id")) {
			fail(w, notFound("trace"))
			return
		}
		w.WriteHeader(204)
	})
	handle("GET /api/slow-subscribers", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, mo.Slow()) })
}
