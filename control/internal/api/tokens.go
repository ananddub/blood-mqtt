package api

import (
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/observability"
)

func (a *Server) identityRoutes(r routes) {
	r.get("/me", func(c echo.Context) error {
		who := c.Get(identityKey).(identity)
		return c.JSON(http.StatusOK, map[string]any{"sub": who.Sub, "role": who.Role, "rank": auth.RoleRank[who.Role]})
	})
	r.list("/audit", func() any {
		if a.Audit == nil {
			return []observability.AuditEntry{}
		}
		return a.Audit.List()
	})
	// Hands a colleague or a script a token with no more than the role named.
	r.post("/tokens", func(c echo.Context) error {
		in, err := read[tokenRequest](c)
		if err != nil {
			return err
		}
		if in.TTL == 0 {
			in.TTL = 8 * 3600
		}
		token := auth.SignToken(a.Config, in.Sub, in.Role, time.Duration(in.TTL)*time.Second, time.Now())
		return c.JSON(http.StatusCreated, map[string]any{"token": token})
	})
}
