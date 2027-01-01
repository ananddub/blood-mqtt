package api

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

func (a *Server) otelRoutes(r routes) {
	p := a.Control
	view := func() any {
		return map[string]any{"config": observability.PublicOTel(p.OTel.Config()), "status": p.OTel.Status()}
	}
	r.list("/otel", view)
	r.put("/otel", func(c echo.Context) error {
		next, err := read[observability.OTelConfig](c)
		if err != nil {
			return err
		}
		old := p.OTel.Config()
		for k, v := range next.Headers {
			// A stored header is sent on only to the endpoint it was given for.
			if v == types.Hidden && next.Endpoint == old.Endpoint {
				next.Headers[k] = old.Headers[k]
			} else if v == types.Hidden {
				return invalid(errors.New("type the header values again for a new endpoint"))
			}
		}
		if err := next.Validate(); err != nil {
			return invalid(err)
		}
		if err := a.update(func(s *store.State) error { s.OTel = next; return nil }, func() { p.OTel.Configure(next) }); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, view())
	})
}

func (a *Server) monitorRoutes(r routes) {
	mo := a.Control.Monitor
	r.list("/traces", func() any { return mo.Tracer.List() })
	r.post("/traces", func(c echo.Context) error {
		in, err := read[traceRequest](c)
		if err != nil {
			return err
		}
		t, err := mo.Tracer.Start(in.ClientID, in.Topic)
		if err != nil {
			return invalid(err)
		}
		return c.JSON(http.StatusCreated, t)
	})
	r.get("/traces/:id", func(c echo.Context) error {
		after, _ := strconv.ParseUint(c.QueryParam("after"), 10, 64)
		entries, ok := mo.Tracer.Entries(c.Param("id"), after)
		if !ok {
			return notFound("trace")
		}
		return c.JSON(http.StatusOK, entries)
	})
	r.delete("/traces/:id", func(c echo.Context) error {
		if !mo.Tracer.Stop(c.Param("id")) {
			return notFound("trace")
		}
		return c.NoContent(http.StatusNoContent)
	})
	r.list("/slow-subscribers", func() any { return mo.Slow() })
}
