package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// messageRoutes serves delayed publish, rewrites and auto-subscribe.
func (a *Server) messageRoutes(r routes) {
	p := a.Control
	r.list("/delayed", func() any { return p.Engine.Delayed.List() })
	r.delete("/delayed/:id", func(c echo.Context) error {
		id, err := strconv.ParseUint(c.Param("id"), 10, 64)
		if err != nil || !p.Engine.Delayed.Remove(id) {
			return notFound("delayed message")
		}
		return c.NoContent(http.StatusNoContent)
	})

	r.list("/rewrites", func() any { return append([]rules.Rewrite{}, p.Store.Get().Rewrites...) })
	setRewrites := func() { _ = p.Engine.SetRewrites(p.Store.Get().Rewrites) }
	r.post("/rewrites", func(c echo.Context) error {
		x, err := read[rules.Rewrite](c)
		if err != nil {
			return err
		}
		if x.ID == "" {
			x.ID = types.NewID("rewrite-")
		}
		if err := rules.CheckRewrite(x); err != nil {
			return invalid(err)
		}
		if err := a.update(func(s *store.State) error {
			if slices.ContainsFunc(s.Rewrites, func(o rules.Rewrite) bool { return o.ID == x.ID }) {
				return httpError{409, "name_taken", "a rewrite with this id already exists"}
			}
			s.Rewrites = append(s.Rewrites, x)
			return nil
		}, setRewrites); err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, x)
	})
	r.delete("/rewrites/:id", func(c echo.Context) error {
		if err := a.update(func(s *store.State) error {
			n := len(s.Rewrites)
			s.Rewrites = slices.DeleteFunc(s.Rewrites, func(o rules.Rewrite) bool { return o.ID == c.Param("id") })
			if n == len(s.Rewrites) {
				return notFound("rewrite")
			}
			return nil
		}, setRewrites); err != nil {
			return err
		}
		return c.NoContent(http.StatusNoContent)
	})

	r.list("/auto-subscribe", func() any { return append([]rules.AutoSub{}, p.Store.Get().Auto...) })
	r.put("/auto-subscribe", func(c echo.Context) error {
		next, err := read[[]rules.AutoSub](c)
		if err != nil {
			return err
		}
		if len(next) > 32 {
			return invalid(errors.New("at most 32 auto-subscriptions"))
		}
		for _, sub := range next {
			plain := strings.NewReplacer("${clientid}", "c", "${username}", "u").Replace(sub.Topic)
			if !types.ValidFilter(plain) {
				return invalid(errors.New("each needs a topic filter and a QoS of 0, 1 or 2"))
			}
		}
		if err := a.update(func(s *store.State) error { s.Auto = next; return nil }, p.PushPolicy); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, next)
	})
}
