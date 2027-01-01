package main

// Dashboard roles. Every API route goes through guard, which checks the role of
// the token and records changes in the audit log.

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

const (
	roleViewer = iota + 1
	roleOperator
	roleAdmin
)

var roleRank = map[string]int{"viewer": roleViewer, "operator": roleOperator, "admin": roleAdmin}

// operatorRoutes act on the running broker without changing its configuration.
// Traces show payloads, so reading them is not a viewer's either.
var operatorRoutes = []string{
	"POST /api/clients/{id}/kick", "POST /api/banned", "DELETE /api/banned/{by}/{value}",
	"POST /api/rules/test", "DELETE /api/delayed/{id}",
	"GET /api/traces", "POST /api/traces", "GET /api/traces/{id}", "DELETE /api/traces/{id}",
}

var adminReads = []string{"GET /api/audit"}

// requiredRole is the least role for a route pattern.
func requiredRole(pattern string) int {
	switch {
	case slices.Contains(operatorRoutes, pattern):
		return roleOperator
	case strings.HasPrefix(pattern, "GET ") && !slices.Contains(adminReads, pattern):
		return roleViewer
	}
	return roleAdmin
}

type identity struct{ Sub, Role string }

type identityKey struct{}

func (a *api) guard(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		var c *claims
		err := errToken
		if ok {
			c, err = verifyToken(token, a.cfg, time.Now())
		}
		if err != nil {
			writeError(w, 401, "unauthorized", "a valid bearer token is required")
			return
		}
		who := identity{c.Sub, c.Role}
		// A test of a statement changes nothing.
		audited := r.Method != http.MethodGet && r.Pattern != "POST /api/rules/test" && a.audit != nil
		var detail map[string]any
		if audited {
			detail = auditDetail(w, r)
		}
		rec := &statusRecorder{ResponseWriter: w, status: 200}
		if roleRank[c.Role] < requiredRole(r.Pattern) {
			writeError(rec, 403, "forbidden", "your role does not allow this")
		} else {
			next(rec, r.WithContext(context.WithValue(r.Context(), identityKey{}, who)))
		}
		if audited {
			ip, _, _ := net.SplitHostPort(r.RemoteAddr)
			a.audit.add(AuditEntry{Time: time.Now().UnixMilli(), Actor: who.Sub, Role: who.Role,
				Method: r.Method, Path: r.URL.Path, Status: rec.status, Remote: ip, Detail: detail})
		}
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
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

// AuditEntry is one change somebody made, or was refused.
type AuditEntry struct {
	Time   int64          `json:"time"` // ms
	Actor  string         `json:"actor"`
	Role   string         `json:"role"`
	Method string         `json:"method"`
	Path   string         `json:"path"`
	Status int            `json:"status"`
	Remote string         `json:"remote"`
	Detail map[string]any `json:"detail,omitempty"`
}

const (
	auditKeep    = 1000
	auditMaxSize = 8 << 20
)

// Audit keeps the latest entries in memory and appends each to an owner-only
// JSON-lines file, which is renamed to .1 when it grows large.
type Audit struct {
	path    string
	mu      sync.Mutex
	entries []AuditEntry
}

func openAudit(path string) (*Audit, error) {
	a := &Audit{path: path}
	raw, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	for _, line := range bytes.Split(raw, []byte("\n")) {
		var e AuditEntry
		if json.Unmarshal(line, &e) == nil && e.Time != 0 {
			a.entries = append(a.entries, e)
		}
	}
	a.trim()
	return a, nil
}

func (a *Audit) trim() {
	if n := len(a.entries) - auditKeep; n > 0 {
		a.entries = slices.Delete(a.entries, 0, n)
	}
}

func (a *Audit) add(e AuditEntry) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.entries = append(a.entries, e)
	a.trim()
	if s, err := os.Stat(a.path); err == nil && s.Size() > auditMaxSize {
		_ = os.Rename(a.path, a.path+".1")
	}
	line, _ := json.Marshal(e)
	f, err := os.OpenFile(a.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(line, '\n'))
		if cerr := f.Close(); err == nil {
			err = cerr
		}
	}
	if err != nil {
		log.Printf("cannot write the audit log: %v", err)
	}
}

// List is newest first.
func (a *Audit) List() []AuditEntry {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := append([]AuditEntry{}, a.entries...)
	slices.Reverse(out)
	return out
}

// signToken makes an HS256 dashboard token.
func signToken(cfg *Config, sub, role string, ttl time.Duration, now time.Time) string {
	claims := map[string]any{"sub": sub, "role": role, "iat": now.Unix(), "exp": now.Add(ttl).Unix()}
	if cfg.JWT.Issuer != "" {
		claims["iss"] = cfg.JWT.Issuer
	}
	if cfg.JWT.Audience != "" {
		claims["aud"] = cfg.JWT.Audience
	}
	part := func(v any) string {
		b, _ := json.Marshal(v)
		return base64.RawURLEncoding.EncodeToString(b)
	}
	signed := part(map[string]string{"alg": "HS256", "typ": "JWT"}) + "." + part(claims)
	return signed + "." + base64.RawURLEncoding.EncodeToString(hmacSHA256([]byte(cfg.JWT.Secret), signed))
}

const maxTokenTTL = 30 * 24 * time.Hour

func (a *api) identityRoutes(routes *http.ServeMux) {
	routes.HandleFunc("GET /api/me", a.guard(func(w http.ResponseWriter, r *http.Request) {
		who := r.Context().Value(identityKey{}).(identity)
		writeJSON(w, 200, map[string]any{"sub": who.Sub, "role": who.Role, "rank": roleRank[who.Role]})
	}))
	routes.HandleFunc("GET /api/audit", a.guard(func(w http.ResponseWriter, r *http.Request) {
		if a.audit == nil {
			writeJSON(w, 200, []AuditEntry{})
			return
		}
		writeJSON(w, 200, a.audit.List())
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
		if in.Sub == "" || len(in.Sub) > 128 || roleRank[in.Role] == 0 || in.TTL < 60 || in.TTL > int64(maxTokenTTL/time.Second) {
			writeError(w, 422, "invalid", "give sub, a role (viewer, operator or admin) and ttl_seconds from 60 to 30 days")
			return
		}
		writeJSON(w, 201, map[string]any{"token": signToken(a.cfg, in.Sub, in.Role, time.Duration(in.TTL)*time.Second, time.Now())})
	}))
}
