package api

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/store"
)

// accessRoutes serves bans, kicks, logins and access rules.
func (a *Server) accessRoutes(r routes) {
	p := a.Control
	r.list("/banned", func() any { return append([]auth.Ban{}, p.Store.Get().Banned...) })
	r.post("/banned", func(c echo.Context) error {
		in, err := read[banRequest](c)
		if err != nil {
			return err
		}
		if err := in.Ban.Validate(); err != nil {
			return invalid(errors.Join(errors.New("invalid ban"), err))
		}
		if in.Seconds > 0 {
			in.Until = time.Now().Unix() + in.Seconds
		}
		if err := a.update(func(s *store.State) error {
			s.Banned = slices.DeleteFunc(s.Banned, func(b auth.Ban) bool { return b.By == in.By && b.Value == in.Value })
			s.Banned = append(s.Banned, in.Ban)
			return nil
		}, p.PushPolicy); err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, in.Ban)
	})
	r.delete("/banned/:by/:value", func(c echo.Context) error {
		if err := a.update(func(s *store.State) error {
			n := len(s.Banned)
			s.Banned = slices.DeleteFunc(s.Banned, func(b auth.Ban) bool { return b.By == c.Param("by") && b.Value == c.Param("value") })
			if n == len(s.Banned) {
				return notFound("ban")
			}
			return nil
		}, p.PushPolicy); err != nil {
			return err
		}
		return c.NoContent(http.StatusNoContent)
	})

	r.post("/clients/:id/kick", func(c echo.Context) error {
		found, err := p.Broker.Kick(c.Param("id"))
		switch {
		case err != nil:
			return httpError{503, "broker_unavailable", "the broker is not answering"}
		case !found:
			return httpError{404, "not_found", "this client is not connected"}
		}
		return c.NoContent(http.StatusNoContent)
	})

	r.list("/auth", func() any { return auth.PublicBackends(p.Store.Get().Auth) })
	r.put("/auth", func(c echo.Context) error {
		next, err := read[[]auth.Backend](c)
		if err != nil {
			return err
		}
		if err := a.update(func(s *store.State) error {
			auth.RestoreSecrets(next, s.Auth)
			for _, b := range next {
				if err := b.Validate(); err != nil {
					return err
				}
			}
			s.Auth = next
			return nil
		}, nil); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, auth.PublicBackends(next))
	})
	r.list("/auth/users", func() any {
		out := []map[string]string{}
		for _, u := range p.Store.Get().Users {
			out = append(out, map[string]string{"username": u.Username})
		}
		return out
	})
	// POST adds a user or sets a new password.
	r.post("/auth/users", func(c echo.Context) error {
		in, err := read[userRequest](c)
		if err != nil {
			return err
		}
		hash, err := auth.HashPassword(in.Password)
		if err != nil {
			return invalid(err)
		}
		if err := a.update(func(s *store.State) error {
			s.Users = slices.DeleteFunc(s.Users, func(u auth.User) bool { return u.Username == in.Username })
			s.Users = append(s.Users, auth.User{Username: in.Username, Hash: hash})
			return nil
		}, nil); err != nil {
			return err
		}
		return c.JSON(http.StatusCreated, map[string]string{"username": in.Username})
	})
	r.delete("/auth/users/:name", func(c echo.Context) error {
		if err := a.update(func(s *store.State) error {
			n := len(s.Users)
			s.Users = slices.DeleteFunc(s.Users, func(u auth.User) bool { return u.Username == c.Param("name") })
			if n == len(s.Users) {
				return notFound("user")
			}
			return nil
		}, nil); err != nil {
			return err
		}
		return c.NoContent(http.StatusNoContent)
	})

	// The broker takes its access rules when it starts, so a change waits for
	// "apply", which restarts it.
	acl := func() any {
		s := p.Store.Get()
		if s.ACL.Rules == nil {
			s.ACL.Rules = []auth.ACLRule{}
		}
		pending := s.ACL.Fallback != s.AppliedFrom.Fallback || !slices.Equal(s.ACL.Rules, s.AppliedFrom.Rules)
		return map[string]any{"fallback": s.ACL.Fallback, "rules": s.ACL.Rules, "pending": pending, "applied_rules": len(s.Applied.Rules)}
	}
	r.list("/acl", acl)
	r.put("/acl", func(c echo.Context) error {
		next, err := read[auth.ACL](c)
		if err != nil {
			return err
		}
		if err := next.Validate(); err != nil {
			return invalid(err)
		}
		if err := a.update(func(s *store.State) error { s.ACL = next; return nil }, nil); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, acl())
	})
	r.post("/acl/apply", func(c echo.Context) error {
		ctx, cancel := context.WithTimeout(c.Request().Context(), testTimeout)
		defer cancel()
		extra, err := p.Auth.LoadBackendRules(ctx, p.Store.Get().Auth)
		if err != nil {
			return httpError{502, "connection_failed", err.Error()}
		}
		if err := a.update(func(s *store.State) error {
			s.Applied = auth.ACL{Fallback: s.ACL.Fallback, Rules: append(slices.Clone(s.ACL.Rules), extra...)}
			s.AppliedFrom = s.ACL
			return s.Applied.Validate()
		}, p.Broker.Restart); err != nil {
			return err
		}
		return c.JSON(http.StatusOK, acl())
	})
}
