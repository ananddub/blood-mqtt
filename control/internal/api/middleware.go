package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/labstack/echo/v4"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/observability"
)

// Dashboard roles. Every API route goes through guard, which checks the role of
// the token and records changes in the audit log.

// operatorRoutes act on the running broker without changing its configuration.
// Traces show payloads, so reading them is not a viewer's either.
var operatorRoutes = []string{
	"POST /api/clients/:id/kick", "POST /api/banned", "DELETE /api/banned/:by/:value",
	"POST /api/rules/test", "DELETE /api/delayed/:id",
	"GET /api/traces", "POST /api/traces", "GET /api/traces/:id", "DELETE /api/traces/:id",
}

var adminReads = []string{"GET /api/audit"}

// requiredRole is the least role for a route pattern.
func requiredRole(pattern string) int {
	switch {
	case slices.Contains(operatorRoutes, pattern):
		return auth.RoleOperator
	case strings.HasPrefix(pattern, "GET ") && !slices.Contains(adminReads, pattern):
		return auth.RoleViewer
	}
	return auth.RoleAdmin
}

type identity struct{ Sub, Role string }

const identityKey = "identity"

// guard checks the role of the token and records changes in the audit log.
func (a *Server) guard(next echo.HandlerFunc) echo.HandlerFunc {
	return func(c echo.Context) error {
		r := c.Request()
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var claims *auth.Claims
		err := auth.ErrToken
		if ok {
			claims, err = auth.VerifyToken(token, a.Config, time.Now())
		}
		if err != nil {
			return httpError{401, "unauthorized", "a valid bearer token is required"}
		}
		who := identity{claims.Sub, claims.Role}
		method := r.Method
		if method == http.MethodHead {
			method = http.MethodGet
		}
		pattern := method + " " + c.Path()
		// A test of a statement changes nothing.
		audited := method != http.MethodGet && pattern != "POST /api/rules/test" && a.Audit != nil
		var detail map[string]any
		if audited {
			detail = auditDetail(c.Response(), r)
		}
		if auth.RoleRank[claims.Role] < requiredRole(pattern) {
			err = httpError{403, "forbidden", "your role does not allow this"}
		} else {
			c.Set(identityKey, who)
			err = next(c)
		}
		// The answer is written here so that its status can be logged.
		if err != nil {
			c.Error(err)
		}
		if audited {
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			a.Audit.Add(observability.AuditEntry{Time: time.Now().UnixMilli(), Actor: who.Sub, Role: who.Role,
				Method: r.Method, Path: r.URL.Path, Status: c.Response().Status, Remote: ip, Detail: detail})
		}
		return nil
	}
}

// auditFields are the only parts of a request body that are logged: names and
// switches, never anything that can hold a secret.
var auditFields = []string{"id", "name", "kind", "type", "username", "sub", "role", "by", "value", "enabled", "client_id", "topic", "filter"}

// auditDetail reads those fields and leaves the body to be read again.
func auditDetail(w http.ResponseWriter, r *http.Request) map[string]any {
	raw, _ := io.ReadAll(http.MaxBytesReader(w, r.Body, 2<<20))
	r.Body = io.NopCloser(bytes.NewReader(raw))
	var body any
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	switch v := body.(type) {
	case []any:
		return map[string]any{"items": len(v)}
	case map[string]any:
		out := map[string]any{}
		for _, k := range auditFields {
			switch x := v[k].(type) {
			case string:
				out[k] = strings.ToValidUTF8(x[:min(len(x), 200)], "")
			case bool, float64:
				out[k] = x
			}
		}
		return out
	}
	return nil
}
