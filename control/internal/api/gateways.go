package api

import (
	"net/http"
	"slices"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/store"
)

func (a *Server) gatewayRoutes(r routes) {
	p := a.Control
	views := func() any { return p.Gateways.Views(p.Store.Get().Gateways) }
	r.list("/gateways", views)
	r.put("/gateways/:name", func(c echo.Context) error {
		name := c.Param("name")
		if !slices.Contains(gateway.Names, name) {
			return notFound("gateway")
		}
		in, err := read[gateway.Config](c)
		if err != nil {
			return err
		}
		if err := in.Validate(); err != nil {
			return invalid(err)
		}
		p.GatewayMu.Lock()
		defer p.GatewayMu.Unlock()
		old := gateway.ConfigFor(p.Store.Get().Gateways, name)
		if err := p.Gateways.Apply(name, in); err != nil {
			// What ran before keeps running.
			_ = p.Gateways.Apply(name, old)
			return httpError{422, "cannot_listen", "cannot start the gateway: " + err.Error()}
		}
		if err := a.update(func(s *store.State) error {
			if s.Gateways == nil {
				s.Gateways = map[string]gateway.Config{}
			}
			s.Gateways[name] = in
			return nil
		}, nil); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, views())
	})
}
