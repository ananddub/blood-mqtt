package api

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/auth"
)

// Core is what the API needs of the core.
type Core interface {
	Get(ctx context.Context, path, authorization string) (int, []byte, error)
	Up() bool
}

func (a *Server) fromCore(c echo.Context, path string) (int, []byte, error) {
	status, body, err := a.Core.Get(c.Request().Context(), path, "Bearer "+auth.AdminToken(a.Config, time.Now()))
	if err != nil {
		return 0, nil, httpError{503, "broker_unavailable", "the broker is not answering"}
	}
	return status, body, nil
}

// stats is the broker's snapshot with the bridge numbers of this process.
func (a *Server) stats(c echo.Context) error {
	status, body, err := a.fromCore(c, "/api/stats")
	if err != nil {
		return err
	}
	stats := map[string]json.RawMessage{}
	if status != 200 || json.Unmarshal(body, &stats) != nil {
		return httpError{502, "broker_error", "the broker did not return its state"}
	}
	t, count, active := a.Manager.Totals()
	for k, v := range map[string]any{
		"uptime_seconds": int64(time.Since(a.Started).Seconds()),
		"bridges":        count, "active_bridges": active,
		"events": a.Manager.Events.Load(), "matched": t.Matched, "forwarded": t.Forwarded,
		"failed": t.Failed, "bridge_dropped": t.Dropped, "unsupported": t.Unsupported,
	} {
		stats[k], _ = json.Marshal(v)
	}
	return c.JSON(http.StatusOK, stats)
}

func (a *Server) client(c echo.Context) error {
	status, body, err := a.fromCore(c, c.Request().URL.EscapedPath())
	if err != nil {
		return err
	}
	return c.Blob(status, echo.MIMEApplicationJSON, body)
}
