package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/store"
)

// accessRoutes serves bans, kicks, logins and access rules.
func (a *Server) accessRoutes(handle func(string, http.HandlerFunc), list func(string, func() any)) {
	c := a.Control
	list("/api/banned", func() any { return append([]auth.Ban{}, c.Store.Get().Banned...) })
	handle("POST /api/banned", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct {
			auth.Ban
			Seconds int64 `json:"seconds"`
		}](w, r)
		if !ok {
			return
		}
		if err := in.Ban.Validate(); err != nil || in.Seconds < 0 {
			fail(w, errors.Join(errors.New("invalid ban"), err))
			return
		}
		if in.Seconds > 0 {
			in.Until = time.Now().Unix() + in.Seconds
		}
		if a.update(w, 201, func(s *store.State) error {
			s.Banned = slices.DeleteFunc(s.Banned, func(b auth.Ban) bool { return b.By == in.By && b.Value == in.Value })
			s.Banned = append(s.Banned, in.Ban)
			return nil
		}, c.PushPolicy) {
			writeJSON(w, 201, in.Ban)
		}
	})
	handle("DELETE /api/banned/{by}/{value}", func(w http.ResponseWriter, r *http.Request) {
		a.update(w, 204, func(s *store.State) error {
			n := len(s.Banned)
			s.Banned = slices.DeleteFunc(s.Banned, func(b auth.Ban) bool { return b.By == r.PathValue("by") && b.Value == r.PathValue("value") })
			if n == len(s.Banned) {
				return notFound("ban")
			}
			return nil
		}, c.PushPolicy)
	})

	handle("POST /api/clients/{id}/kick", func(w http.ResponseWriter, r *http.Request) {
		found, err := c.Broker.Kick(r.PathValue("id"))
		switch {
		case err != nil:
			writeError(w, 503, "broker_unavailable", "the broker is not answering")
		case !found:
			writeError(w, 404, "not_found", "this client is not connected")
		default:
			w.WriteHeader(204)
		}
	})

	list("/api/auth", func() any { return auth.PublicBackends(c.Store.Get().Auth) })
	handle("PUT /api/auth", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[[]auth.Backend](w, r)
		if !ok {
			return
		}
		if a.update(w, 200, func(s *store.State) error {
			auth.RestoreSecrets(next, s.Auth)
			for _, b := range next {
				if err := b.Validate(); err != nil {
					return err
				}
			}
			s.Auth = next
			return nil
		}, nil) {
			writeJSON(w, 200, auth.PublicBackends(next))
		}
	})
	list("/api/auth/users", func() any {
		out := []map[string]string{}
		for _, u := range c.Store.Get().Users {
			out = append(out, map[string]string{"username": u.Username})
		}
		return out
	})
	// POST adds a user or sets a new password.
	handle("POST /api/auth/users", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct{ Username, Password string }](w, r)
		if !ok {
			return
		}
		if in.Username == "" || len(in.Username) > 256 || len(in.Password) < 8 || len(in.Password) > 1024 {
			fail(w, errors.New("give a username and a password of at least 8 characters"))
			return
		}
		hash, err := auth.HashPassword(in.Password)
		if err != nil {
			fail(w, err)
			return
		}
		if a.update(w, 201, func(s *store.State) error {
			s.Users = slices.DeleteFunc(s.Users, func(u auth.User) bool { return u.Username == in.Username })
			s.Users = append(s.Users, auth.User{Username: in.Username, Hash: hash})
			return nil
		}, nil) {
			writeJSON(w, 201, map[string]string{"username": in.Username})
		}
	})
	handle("DELETE /api/auth/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		a.update(w, 204, func(s *store.State) error {
			n := len(s.Users)
			s.Users = slices.DeleteFunc(s.Users, func(u auth.User) bool { return u.Username == r.PathValue("name") })
			if n == len(s.Users) {
				return notFound("user")
			}
			return nil
		}, nil)
	})

	// The broker takes its access rules when it starts, so a change waits for
	// "apply", which restarts it.
	acl := func() any {
		s := c.Store.Get()
		if s.ACL.Rules == nil {
			s.ACL.Rules = []auth.ACLRule{}
		}
		pending := s.ACL.Fallback != s.AppliedFrom.Fallback || !slices.Equal(s.ACL.Rules, s.AppliedFrom.Rules)
		return map[string]any{"fallback": s.ACL.Fallback, "rules": s.ACL.Rules, "pending": pending, "applied_rules": len(s.Applied.Rules)}
	}
	list("/api/acl", acl)
	handle("PUT /api/acl", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[auth.ACL](w, r)
		if !ok {
			return
		}
		if err := next.Validate(); err != nil {
			fail(w, err)
			return
		}
		if a.update(w, 200, func(s *store.State) error { s.ACL = next; return nil }, nil) {
			writeJSON(w, 200, acl())
		}
	})
	handle("POST /api/acl/apply", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
		defer cancel()
		extra, err := c.Auth.LoadBackendRules(ctx, c.Store.Get().Auth)
		if err != nil {
			writeError(w, 502, "connection_failed", err.Error())
			return
		}
		if a.update(w, 200, func(s *store.State) error {
			s.Applied = auth.ACL{Fallback: s.ACL.Fallback, Rules: append(slices.Clone(s.ACL.Rules), extra...)}
			s.AppliedFrom = s.ACL
			return s.Applied.Validate()
		}, c.Broker.Restart) {
			writeJSON(w, 200, acl())
		}
	})
}
