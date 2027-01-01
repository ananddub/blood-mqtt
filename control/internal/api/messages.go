package api

import (
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// messageRoutes serves delayed publish, rewrites and auto-subscribe.
func (a *Server) messageRoutes(handle func(string, http.HandlerFunc), list func(string, func() any)) {
	c := a.Control
	list("/api/delayed", func() any { return c.Engine.Delayed.List() })
	handle("DELETE /api/delayed/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
		if err != nil || !c.Engine.Delayed.Remove(id) {
			fail(w, notFound("delayed message"))
			return
		}
		w.WriteHeader(204)
	})

	list("/api/rewrites", func() any { return append([]rules.Rewrite{}, c.Store.Get().Rewrites...) })
	setRewrites := func() { _ = c.Engine.SetRewrites(c.Store.Get().Rewrites) }
	handle("POST /api/rewrites", func(w http.ResponseWriter, r *http.Request) {
		x, ok := read[rules.Rewrite](w, r)
		if !ok {
			return
		}
		if x.ID == "" {
			x.ID = types.NewID("rewrite-")
		}
		if err := rules.CheckRewrite(x); err != nil {
			fail(w, err)
			return
		}
		if a.update(w, 201, func(s *store.State) error {
			if slices.ContainsFunc(s.Rewrites, func(o rules.Rewrite) bool { return o.ID == x.ID }) {
				return httpError{409, "name_taken", "a rewrite with this id already exists"}
			}
			s.Rewrites = append(s.Rewrites, x)
			return nil
		}, setRewrites) {
			writeJSON(w, 201, x)
		}
	})
	handle("DELETE /api/rewrites/{id}", func(w http.ResponseWriter, r *http.Request) {
		a.update(w, 204, func(s *store.State) error {
			n := len(s.Rewrites)
			s.Rewrites = slices.DeleteFunc(s.Rewrites, func(o rules.Rewrite) bool { return o.ID == r.PathValue("id") })
			if n == len(s.Rewrites) {
				return notFound("rewrite")
			}
			return nil
		}, setRewrites)
	})

	list("/api/auto-subscribe", func() any { return append([]rules.AutoSub{}, c.Store.Get().Auto...) })
	handle("PUT /api/auto-subscribe", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[[]rules.AutoSub](w, r)
		if !ok {
			return
		}
		if len(next) > 32 {
			fail(w, errors.New("at most 32 auto-subscriptions"))
			return
		}
		for _, a := range next {
			plain := strings.NewReplacer("${clientid}", "c", "${username}", "u").Replace(a.Topic)
			if !types.ValidFilter(plain) || a.QoS < 0 || a.QoS > 2 {
				fail(w, errors.New("each needs a topic filter and a QoS of 0, 1 or 2"))
				return
			}
		}
		if a.update(w, 200, func(s *store.State) error { s.Auto = next; return nil }, c.PushPolicy) {
			writeJSON(w, 200, next)
		}
	})
}
