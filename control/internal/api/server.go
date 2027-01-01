// Package api is the REST API and dashboard server.
package api

import (
	"io/fs"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/labstack/echo/v4"
	"github.com/labstack/echo/v4/middleware"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/observability"
)

// Server answers the HTTP API.
type Server struct {
	Config  *config.Config
	Manager *connectors.Manager
	Core    Core
	Started time.Time
	Control *control.Plane
	Audit   *observability.Audit
}

// routes registers API routes behind the role check.
type routes struct {
	group *echo.Group
	guard echo.MiddlewareFunc
}

func (r routes) add(methods []string, path string, h echo.HandlerFunc) {
	r.group.Match(methods, path, h, plainParams, r.guard)
}

// get also answers HEAD.
func (r routes) get(path string, h echo.HandlerFunc) {
	r.add([]string{http.MethodGet, http.MethodHead}, path, h)
}
func (r routes) post(path string, h echo.HandlerFunc) { r.add([]string{http.MethodPost}, path, h) }
func (r routes) put(path string, h echo.HandlerFunc)  { r.add([]string{http.MethodPut}, path, h) }
func (r routes) delete(path string, h echo.HandlerFunc) {
	r.add([]string{http.MethodDelete}, path, h)
}

// list serves what get returns.
func (r routes) list(path string, get func() any) {
	r.get(path, func(c echo.Context) error { return c.JSON(http.StatusOK, get()) })
}

// Handler serves the API and, from web, the dashboard.
func (a *Server) Handler(web fs.FS) http.Handler { return a.Echo(web) }

// Echo builds the router of the API and the dashboard.
func (a *Server) Echo(web fs.FS) *echo.Echo {
	e := echo.New()
	e.HideBanner, e.HidePort = true, true
	e.Binder = jsonBinder{}
	e.Validator = newValidator()
	e.HTTPErrorHandler = handleError
	e.Pre(escapedPath)
	e.Use(
		middleware.RecoverWithConfig(middleware.RecoverConfig{
			DisableStackAll: true,
			LogErrorFunc: func(_ echo.Context, err error, stack []byte) error {
				log.Printf("panic while serving a request: %v\n%s", err, stack)
				return httpError{http.StatusInternalServerError, "internal", "the request could not be served"}
			},
		}),
		responseHeaders,
		// Any origin is safe: the page sends the token itself, there are no cookies.
		middleware.CORSWithConfig(middleware.CORSConfig{
			Skipper:      func(c echo.Context) bool { return !isAPI(c) },
			AllowOrigins: []string{"*"},
			AllowHeaders: []string{echo.HeaderAuthorization, echo.HeaderContentType},
			AllowMethods: []string{http.MethodGet, http.MethodPost, http.MethodPut, http.MethodDelete, http.MethodOptions},
		}),
	)

	group := e.Group("/api")
	group.Match([]string{http.MethodGet, http.MethodHead}, "/health", a.health)
	r := routes{group, a.guard}
	r.get("/stats", a.stats)
	r.get("/clients/:id", a.client)
	a.bridgeRoutes(r)
	a.identityRoutes(r)
	if a.Control != nil {
		a.monitorRoutes(r)
		a.otelRoutes(r)
		a.gatewayRoutes(r)
		a.ruleRoutes(r)
		a.schemaRoutes(r)
		a.messageRoutes(r)
		a.accessRoutes(r)
	}
	group.Any("/*", func(echo.Context) error { return echo.ErrNotFound })
	e.Any("/*", echo.WrapHandler(http.FileServerFS(web)))
	return e
}

func (a *Server) health(c echo.Context) error {
	status := "ok"
	if !a.Core.Up() {
		status = "degraded"
	}
	return c.JSON(http.StatusOK, map[string]string{"status": status})
}

func isAPI(c echo.Context) bool { return strings.HasPrefix(c.Request().URL.Path, "/api/") }

func responseHeaders(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		h := c.Response().Header()
		h.Set(echo.HeaderXContentTypeOptions, "nosniff")
		if isAPI(c) {
			h.Set(echo.HeaderCacheControl, "no-store")
		}
		return next(c)
	}
}

// escapedPath makes the router match the encoded path, so that an encoded "/"
// stays inside its parameter.
func escapedPath(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		u := c.Request().URL
		u.RawPath = u.EscapedPath()
		return next(c)
	}
}

// plainParams decodes the path parameters. A parameter is one whole segment.
func plainParams(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		values := c.ParamValues()[:len(c.ParamNames())]
		decoded := make([]string, len(values))
		for i, v := range values {
			plain, err := url.PathUnescape(v)
			if err != nil || v == "" || strings.Contains(v, "/") {
				return echo.ErrNotFound
			}
			decoded[i] = plain
		}
		c.SetParamValues(decoded...)
		return next(c)
	}
}
