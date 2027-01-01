package api

import (
	"net/http"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/observability"
)

func (a *Server) identityRoutes(routes *http.ServeMux) {
	routes.HandleFunc("GET /api/me", a.guard(func(w http.ResponseWriter, r *http.Request) {
		who := r.Context().Value(identityKey{}).(identity)
		writeJSON(w, 200, map[string]any{"sub": who.Sub, "role": who.Role, "rank": auth.RoleRank[who.Role]})
	}))
	routes.HandleFunc("GET /api/audit", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if a.Audit == nil {
			writeJSON(w, 200, []observability.AuditEntry{})
			return
		}
		writeJSON(w, 200, a.Audit.List())
	}))
	// Hands a colleague or a script a token with no more than the role named.
	routes.HandleFunc("POST /api/tokens", a.guard(func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct {
			Sub  string `json:"sub"`
			Role string `json:"role"`
			TTL  int64  `json:"ttl_seconds"`
		}](w, r)
		if !ok {
			return
		}
		if in.TTL == 0 {
			in.TTL = 8 * 3600
		}
		if in.Sub == "" || len(in.Sub) > 128 || auth.RoleRank[in.Role] == 0 || in.TTL < 60 || in.TTL > int64(auth.MaxTokenTTL/time.Second) {
			writeError(w, 422, "invalid", "give sub, a role (viewer, operator or admin) and ttl_seconds from 60 to 30 days")
			return
		}
		writeJSON(w, 201, map[string]any{"token": auth.SignToken(a.Config, in.Sub, in.Role, time.Duration(in.TTL)*time.Second, time.Now())})
	}))
}
