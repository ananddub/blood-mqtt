package api

import (
	"context"
	"errors"
	"log"
	"net/http"
	"time"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

// testTimeout stays under the 8 s the dashboard waits for an answer.
const testTimeout = 6 * time.Second

func (a *Server) bridgeRoutes(r routes) {
	r.list("/bridges", func() any {
		views := a.Manager.Views()
		if a.Control != nil {
			views = a.Control.WithRoutes(views)
		}
		return views
	})
	r.post("/bridges", a.createBridge)
	r.post("/bridges/test", a.testBridge)
	r.delete("/bridges/:name", a.removeBridge)
}

func readBridge(c echo.Context) (config.Bridge, error) {
	b, err := read[config.Bridge](c)
	if err == nil {
		if bad := b.Validate(); bad != nil {
			err = httpError{422, "invalid_bridge", bad.Error()}
		}
	}
	return b, err
}

var errConfigSave = httpError{500, "save_failed", "the configuration file could not be written"}

func (a *Server) createBridge(c echo.Context) error {
	b, err := readBridge(c)
	if err != nil {
		return err
	}
	err = a.Manager.Add(b)
	var se *types.SaveError
	switch {
	case errors.Is(err, connectors.ErrNameTaken):
		return httpError{409, "name_taken", err.Error()}
	case errors.As(err, &se):
		log.Printf("cannot save the configuration: %v", se.Err)
		return errConfigSave
	case err != nil:
		return httpError{422, "invalid_bridge", redact.Error(err, b.URL, b.Headers)}
	}
	v, _ := a.Manager.View(b.Name)
	return c.JSON(http.StatusCreated, v)
}

// testBridge connects to the sink for real; nothing is saved.
func (a *Server) testBridge(c echo.Context) error {
	b, err := readBridge(c)
	if err != nil {
		return err
	}
	conn, err := connectors.New(b)
	if err != nil {
		return httpError{422, "invalid_bridge", redact.Error(err, b.URL, b.Headers)}
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), testTimeout)
	defer cancel()
	began := time.Now()
	result := make(chan error, 1)
	go func() {
		defer conn.Close()
		result <- conn.Check(ctx)
	}()
	// Not every client library gives up when ctx does.
	select {
	case err = <-result:
	case <-ctx.Done():
		err = errors.New("timed out")
	}
	if err != nil {
		return httpError{502, "connection_failed", "Connection failed: " + redact.Error(err, b.URL, b.Headers)}
	}
	return c.JSON(http.StatusOK, map[string]any{"valid": true, "endpoint": redact.URL(b.URL), "latency_ms": time.Since(began).Milliseconds()})
}

func (a *Server) removeBridge(c echo.Context) error {
	name := c.Param("name")
	if a.Control != nil {
		a.Control.RulesMu.Lock()
		defer a.Control.RulesMu.Unlock()
		if rule, used := a.Control.BridgeInUse(name); used {
			return httpError{409, "in_use", "rule " + rule + " routes to this bridge"}
		}
	}
	err := a.Manager.Remove(name)
	switch {
	case errors.Is(err, connectors.ErrNotFound):
		return httpError{404, "not_found", err.Error()}
	case err != nil:
		log.Printf("cannot save the configuration: %v", err)
		return errConfigSave
	}
	return c.NoContent(http.StatusNoContent)
}
