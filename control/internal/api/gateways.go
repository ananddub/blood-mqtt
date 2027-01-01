package api

import (
	"net/http"
	"slices"

	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/store"
)

func (a *Server) gatewayRoutes(handle func(string, http.HandlerFunc)) {
	c := a.Control
	handle("GET /api/gateways", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, c.Gateways.Views(c.Store.Get().Gateways))
	})
	handle("PUT /api/gateways/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !slices.Contains(gateway.Names, name) {
			fail(w, notFound("gateway"))
			return
		}
		in, ok := read[gateway.Config](w, r)
		if !ok {
			return
		}
		if err := in.Validate(); err != nil {
			fail(w, err)
			return
		}
		c.GatewayMu.Lock()
		defer c.GatewayMu.Unlock()
		old := gateway.ConfigFor(c.Store.Get().Gateways, name)
		if err := c.Gateways.Apply(name, in); err != nil {
			// What ran before keeps running.
			_ = c.Gateways.Apply(name, old)
			writeError(w, 422, "cannot_listen", "cannot start the gateway: "+err.Error())
			return
		}
		if a.update(w, 200, func(s *store.State) error {
			if s.Gateways == nil {
				s.Gateways = map[string]gateway.Config{}
			}
			s.Gateways[name] = in
			return nil
		}, nil) {
			writeJSON(w, 200, c.Gateways.Views(c.Store.Get().Gateways))
		}
	})
}
