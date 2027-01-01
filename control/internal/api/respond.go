package api

import (
	"encoding/json"
	"errors"
	"log"
	"net/http"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// httpError is an error answered as {"code": ..., "message": ...}.
type httpError struct {
	status        int
	code, message string
}

func (e httpError) Error() string { return e.message }

func notFound(what string) error { return httpError{404, "not_found", "there is no such " + what} }

// invalid makes an error of the control plane a 422, unless it says its own status.
func invalid(err error) error {
	var se *types.SaveError
	var he httpError
	if errors.As(err, &he) || errors.As(err, &se) {
		return err
	}
	return httpError{422, "invalid", err.Error()}
}

// handleError answers for every error a handler returns.
func handleError(err error, c echo.Context) {
	if c.Response().Committed {
		return
	}
	var se *types.SaveError
	var he httpError
	var ee *echo.HTTPError
	switch {
	case errors.As(err, &he):
	case errors.As(err, &se):
		log.Printf("cannot save: %v", se.Err)
		he = httpError{500, "save_failed", "the state file could not be written"}
	// A known path with another method is no route either.
	case errors.As(err, &ee) && (ee.Code == http.StatusNotFound || ee.Code == http.StatusMethodNotAllowed):
		he = httpError{404, "not_found", "there is no such route"}
	default:
		log.Printf("cannot serve %s: %v", c.Request().URL.Path, err)
		he = httpError{500, "internal", "the request could not be served"}
	}
	if err := c.JSON(he.status, map[string]string{"code": he.code, "message": he.message}); err != nil {
		log.Printf("cannot answer: %v", err)
	}
}

// jsonBinder reads a JSON body of limited size, whatever its content type says.
type jsonBinder struct{}

func (jsonBinder) Bind(v any, c echo.Context) error {
	limit, message := int64(2<<20), "the body is not the expected JSON"
	if _, ok := v.(*config.Bridge); ok {
		limit, message = 64<<10, "send a JSON object with name, kind, url and target (topic is optional)"
	}
	if json.NewDecoder(http.MaxBytesReader(c.Response(), c.Request().Body, limit)).Decode(v) != nil {
		return httpError{400, "invalid_json", message}
	}
	return nil
}

// read binds the body and checks its validate tags.
func read[T any](c echo.Context) (T, error) {
	var v T
	if err := c.Bind(&v); err != nil {
		return v, err
	}
	return v, c.Validate(&v)
}

// update saves a change of state and then runs after.
func (a *Server) update(change func(*store.State) error, after func()) error {
	if err := a.Control.Store.Update(change); err != nil {
		return invalid(err)
	}
	if after != nil {
		after()
	}
	return nil
}
