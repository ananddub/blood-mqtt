package main

// The endpoints of rules, schemas, delayed publish, rewrites, auto-subscribe,
// logins, access rules and bans.

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"log"
	"maps"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

// brokerControl is what the control plane asks of the running broker.
type brokerControl interface {
	Publish(outgoing) error
	Kick(clientID string) (bool, error)
	SetPolicy(policy) error
	Username(clientID string) string
	Restart()
}

// Control ties the saved state to the engine and the broker.
type Control struct {
	store   *Store
	engine  *Engine
	schemas *Schemas
	auth    *Auth
	manager *Manager
	broker  brokerControl

	monitor  *Monitor
	otel     *OTel
	gateways *Gateways

	// gatewayMu orders changes of the listeners.
	gatewayMu sync.Mutex
	// policyMu keeps pushes in the order of the changes behind them.
	policyMu sync.Mutex
	// rulesMu spans a change of rules or bridges and the check between them.
	rulesMu sync.Mutex
}

func newControl(cfg *Config, store *Store, manager *Manager, broker brokerControl) (*Control, error) {
	s := store.Get()
	schemas, err := newSchemas(s.Schemas)
	if err != nil {
		return nil, err
	}
	c := &Control{store: store, schemas: schemas, manager: manager, broker: broker, auth: newAuth(cfg, store.Get)}
	c.monitor = newMonitor(&Tracer{})
	c.otel = newOTel(s.OTel, c.metrics)
	manager.Trace(c.otel.Delivered)
	broker0 := "127.0.0.1:" + strconv.Itoa(cfg.Broker.Port)
	c.gateways = newGateways(broker0, store.isBannedIP)
	c.engine = newEngine(manager, schemas, func(m outgoing) error { return c.broker.Publish(m) })
	c.engine.permitted = func(user, id, topic string) bool { return store.applied().Publishes(user, id, topic) }
	c.engine.username = func(id string) string { return c.broker.Username(id) }
	c.engine.banned = func(id string) bool { return store.isBanned(id) }
	if err := c.engine.SetRules(s.Rules); err != nil {
		return nil, err
	}
	if err := c.engine.SetRewrites(s.Rewrites); err != nil {
		return nil, err
	}
	return c, nil
}

// applied and isBanned are read for every message, so they do not copy the
// whole state.
func (st *Store) applied() ACL {
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.s.Applied
}

func (st *Store) isBanned(clientID string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	now := time.Now()
	return slices.ContainsFunc(st.s.Banned, func(b Ban) bool { return b.By == "clientid" && b.Value == clientID && b.live(now) })
}

func (st *Store) isBannedIP(ip string) bool {
	st.mu.Lock()
	defer st.mu.Unlock()
	now, want := time.Now(), net.ParseIP(ip)
	return slices.ContainsFunc(st.s.Banned, func(b Ban) bool { return b.By == "ip" && want.Equal(net.ParseIP(b.Value)) && b.live(now) })
}

// Handle takes one message the broker reported: traces first, then the engine.
func (c *Control) Handle(m Message) {
	c.monitor.tracer.Publish(m)
	m.span = c.otel.Sample()
	start := time.Now()
	c.engine.Handle(m)
	c.otel.Published(m.span, m, start)
}

// metrics is what the OpenTelemetry exporter reports.
func (c *Control) metrics() []metric {
	s := c.monitor.Sample()
	var queued, inflight uint64
	for _, x := range s.Clients {
		queued, inflight = queued+x.Queued, inflight+x.Inflight
	}
	t, count, _ := c.manager.Totals()
	return []metric{
		{"mqtt.connections", s.Connections, false}, {"mqtt.sessions", s.Sessions, false}, {"mqtt.retained", s.Retained, false},
		{"mqtt.queued", queued, false}, {"mqtt.inflight", inflight, false},
		{"mqtt.messages.received", s.MessagesIn, true}, {"mqtt.messages.sent", s.MessagesOut, true}, {"mqtt.events.dropped", s.Dropped, true},
		{"mqtt.bridges", uint64(count), false}, {"mqtt.bridge.matched", t.matched, true}, {"mqtt.bridge.forwarded", t.forwarded, true},
		{"mqtt.bridge.failed", t.failed, true}, {"mqtt.bridge.dropped", t.dropped, true},
	}
}

// publicOTel hides the values of the exporter's headers.
func publicOTel(c OTelConfig) OTelConfig {
	c.Headers = maps.Clone(c.Headers)
	for k := range c.Headers {
		c.Headers[k] = hidden
	}
	return c
}

func (c *Control) otelRoutes(handle func(string, http.HandlerFunc)) {
	view := func() any {
		return map[string]any{"config": publicOTel(c.otel.Config()), "status": c.otel.Status()}
	}
	handle("GET /api/otel", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, view()) })
	handle("PUT /api/otel", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[OTelConfig](w, r)
		if !ok {
			return
		}
		old := c.otel.Config()
		for k, v := range next.Headers {
			// A stored header is sent on only to the endpoint it was given for.
			if v == hidden && next.Endpoint == old.Endpoint {
				next.Headers[k] = old.Headers[k]
			} else if v == hidden {
				fail(w, errors.New("type the header values again for a new endpoint"))
				return
			}
		}
		if err := next.validate(); err != nil {
			fail(w, err)
			return
		}
		if c.update(w, 200, func(s *State) error { s.OTel = next; return nil }, func() { c.otel.Configure(next) }) {
			writeJSON(w, 200, view())
		}
	})
}

// PushPolicy sends the broker the live bans and auto-subscriptions.
func (c *Control) PushPolicy() {
	c.policyMu.Lock()
	defer c.policyMu.Unlock()
	if err := c.broker.SetPolicy(policyOf(c.store.Get(), time.Now())); err != nil {
		log.Printf("cannot send the broker its policy: %v", err)
	}
}

// Expire drops bans that have run out, until ctx ends.
func (c *Control) Expire(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if !slices.ContainsFunc(c.store.Get().Banned, func(b Ban) bool { return !b.live(now) }) {
				continue
			}
			err := c.store.Update(func(s *State) error {
				s.Banned = slices.DeleteFunc(s.Banned, func(b Ban) bool { return !b.live(now) })
				return nil
			})
			if err == nil {
				c.PushPolicy()
			}
		}
	}
}

// fail answers for an error of the control plane.
func fail(w http.ResponseWriter, err error) {
	var se *saveError
	var he httpError
	switch {
	case errors.As(err, &he):
		writeError(w, he.status, he.code, he.message)
	case errors.As(err, &se):
		log.Printf("cannot save: %v", se.error)
		writeError(w, 500, "save_failed", "the state file could not be written")
	default:
		writeError(w, 422, "invalid", err.Error())
	}
}

type httpError struct {
	status        int
	code, message string
}

func (e httpError) Error() string { return e.message }

func notFound(what string) error { return httpError{404, "not_found", "there is no such " + what} }

func read[T any](w http.ResponseWriter, r *http.Request) (T, bool) {
	var v T
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 2<<20)).Decode(&v); err != nil {
		writeError(w, 400, "invalid_json", "the body is not the expected JSON")
		return v, false
	}
	return v, true
}

func newID(prefix string) string { return prefix + strconv.FormatInt(time.Now().UnixNano(), 36) }

const hidden = "***"

// publicBackends hides what the stored backends keep secret.
func publicBackends(list []Backend) []Backend {
	out := []Backend{}
	for _, b := range list {
		if b.URL != "" {
			b.URL = redactURL(b.URL)
		}
		b.Headers = maps.Clone(b.Headers)
		for k := range b.Headers {
			b.Headers[k] = hidden
		}
		out = append(out, b)
	}
	return out
}

// restoreSecrets puts the stored secrets back where the client returned a
// redacted value unchanged, and gives new backends an ID.
func restoreSecrets(next, old []Backend) {
	for i := range next {
		n := &next[i]
		for _, o := range old {
			if o.Type != n.Type || (n.ID != "" && o.ID != n.ID) {
				continue
			}
			if o.URL != "" && n.URL == redactURL(o.URL) {
				n.URL = o.URL
			}
			// Headers follow the URL, so a new host never gets an old secret.
			for k, v := range n.Headers {
				if v == hidden && n.URL == o.URL {
					n.Headers[k] = o.Headers[k]
				}
			}
		}
		if n.ID == "" {
			n.ID = rand.Text()
		}
	}
}

func (c *Control) checkRule(r Rule) error {
	if _, err := compileRule(r); err != nil {
		return err
	}
	if r.Schema != "" && !c.schemas.Has(r.Schema) {
		return errors.New("there is no schema " + r.Schema)
	}
	for _, a := range slices.Concat(r.Actions, r.Fallback) {
		if _, ok := c.manager.View(a.Bridge); a.Type == "bridge" && !ok {
			return errors.New("there is no bridge " + a.Bridge)
		}
	}
	return nil
}

// withRoutes adds to each connector the rules that send to it.
func (c *Control) withRoutes(views []BridgeView) []BridgeView {
	for _, r := range c.store.Get().Rules {
		q, err := ParseSQL(r.SQL)
		if err != nil {
			continue
		}
		for i := range views {
			sends := func(a Action) bool { return a.Type == "bridge" && a.Bridge == views[i].Name }
			direct := slices.ContainsFunc(r.Actions, sends)
			if direct || slices.ContainsFunc(r.Fallback, sends) {
				views[i].Routes = append(views[i].Routes, Route{r.ID, q.From, r.Enabled, !direct})
			}
		}
	}
	return views
}

// bridgeInUse names a rule that routes to the bridge.
func (c *Control) bridgeInUse(name string) (string, bool) {
	for _, r := range c.store.Get().Rules {
		for _, a := range slices.Concat(r.Actions, r.Fallback) {
			if a.Type == "bridge" && a.Bridge == name {
				return r.ID, true
			}
		}
	}
	return "", false
}

func (c *Control) saveRule(w http.ResponseWriter, r *http.Request, id string) {
	rule, ok := read[Rule](w, r)
	if !ok {
		return
	}
	creating := id == ""
	if !creating {
		rule.ID = id
	} else if rule.ID == "" {
		rule.ID = newID("rule-")
	}
	c.rulesMu.Lock()
	defer c.rulesMu.Unlock()
	err := c.checkRule(rule)
	if err == nil {
		err = c.store.Update(func(s *State) error {
			i := slices.IndexFunc(s.Rules, func(o Rule) bool { return o.ID == rule.ID })
			switch {
			case creating && i >= 0:
				return httpError{409, "name_taken", "a rule with this id already exists"}
			case !creating && i < 0:
				return notFound("rule")
			case creating:
				s.Rules = append(s.Rules, rule)
			default:
				s.Rules[i] = rule
			}
			return nil
		})
	}
	if err == nil {
		err = c.engine.SetRules(c.store.Get().Rules)
	}
	if err != nil {
		fail(w, err)
		return
	}
	status := 200
	if creating {
		status = 201
	}
	writeJSON(w, status, rule)
}

// testResult is the answer of the SQL tester. Outputs is set when a rule can
// give several (FOREACH, a window), and Output is then the first.
type testResult struct {
	Matched bool           `json:"matched"`
	Reason  string         `json:"reason,omitempty"`
	Output  map[string]any `json:"output,omitempty"`

	Outputs []map[string]any `json:"outputs,omitempty"`
	Note    string           `json:"note,omitempty"`
}

// testRule runs a statement on a sample; nothing is sent anywhere.
func (c *Control) testRule(w http.ResponseWriter, r *http.Request) {
	in, ok := read[struct {
		SQL      string `json:"sql"`
		Topic    string `json:"topic"`
		Payload  string `json:"payload"`
		ClientID string `json:"clientid"`
		Username string `json:"username"`
		QoS      byte   `json:"qos"`
		Schema   string `json:"schema"`
	}](w, r)
	if !ok {
		return
	}
	q, err := ParseSQL(in.SQL)
	if err != nil {
		writeError(w, 422, "invalid_sql", err.Error())
		return
	}
	if !validTopicName(in.Topic) {
		writeError(w, 422, "invalid", "give a sample topic without wildcards")
		return
	}
	if !slices.ContainsFunc(q.From, func(f string) bool { return topicMatches(f, in.Topic) }) {
		writeJSON(w, 200, testResult{Reason: "the topic does not match FROM"})
		return
	}
	e := &env{msg: Message{Topic: in.Topic, Payload: []byte(in.Payload), QoS: in.QoS, ClientID: in.ClientID},
		username: in.Username, now: time.Now(), schemas: c.schemas}
	var results []result
	if q.window == nil {
		results, err = q.Run(e)
	} else if matched, werr := q.matches(e); matched {
		results, err = q.aggregateRows([]*env{e})
	} else {
		err = werr
	}
	if err != nil {
		writeError(w, 422, "invalid_sql", err.Error())
		return
	}
	if len(results) == 0 {
		reason := "WHERE is not true for this message"
		if ok, _ := q.matches(e); ok && q.each != nil {
			reason = "FOREACH gave no items: it needs an array with an item INCASE keeps"
		}
		writeJSON(w, 200, testResult{Reason: reason})
		return
	}
	if in.Schema != "" {
		if _, err := c.schemas.Decode(in.Schema, e.msg.Payload); err != nil {
			writeJSON(w, 200, testResult{Reason: "schema " + in.Schema + ": " + err.Error()})
			return
		}
	}
	answer := testResult{Matched: true, Output: results[0].out}
	if q.each != nil || q.window != nil {
		for _, r := range results {
			answer.Outputs = append(answer.Outputs, r.out)
		}
	}
	if q.window != nil {
		answer.Note = "window preview: the aggregates cover this one sample"
	}
	writeJSON(w, 200, answer)
}

// update saves a change of state and answers with no content.
func (c *Control) update(w http.ResponseWriter, status int, change func(*State) error, after func()) bool {
	if err := c.store.Update(change); err != nil {
		fail(w, err)
		return false
	}
	if after != nil {
		after()
	}
	if status == 204 {
		w.WriteHeader(204)
	}
	return true
}

func (c *Control) routes(mux *http.ServeMux, admin func(http.HandlerFunc) http.HandlerFunc) {
	handle := func(pattern string, h http.HandlerFunc) { mux.HandleFunc(pattern, admin(h)) }
	list := func(pattern string, get func() any) {
		handle("GET "+pattern, func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, get()) })
	}

	c.monitor.routes(handle)
	c.otelRoutes(handle)
	c.gatewayRoutes(handle)

	list("/api/rules", func() any { return c.engine.Views() })
	handle("POST /api/rules", func(w http.ResponseWriter, r *http.Request) { c.saveRule(w, r, "") })
	handle("POST /api/rules/test", c.testRule)
	handle("PUT /api/rules/{id}", func(w http.ResponseWriter, r *http.Request) { c.saveRule(w, r, r.PathValue("id")) })
	handle("DELETE /api/rules/{id}", func(w http.ResponseWriter, r *http.Request) {
		c.rulesMu.Lock()
		defer c.rulesMu.Unlock()
		c.update(w, 204, func(s *State) error {
			n := len(s.Rules)
			s.Rules = slices.DeleteFunc(s.Rules, func(o Rule) bool { return o.ID == r.PathValue("id") })
			if n == len(s.Rules) {
				return notFound("rule")
			}
			return nil
		}, func() { _ = c.engine.SetRules(c.store.Get().Rules) })
	})

	list("/api/schemas", func() any { return c.schemas.List() })
	saveSchemas := func(list []Schema) error {
		return c.store.Update(func(s *State) error { s.Schemas = list; return nil })
	}
	handle("POST /api/schemas", func(w http.ResponseWriter, r *http.Request) {
		if x, ok := read[Schema](w, r); ok {
			if err := c.schemas.Put(x, saveSchemas); err != nil {
				fail(w, err)
				return
			}
			writeJSON(w, 201, x)
		}
	})
	handle("DELETE /api/schemas/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		c.rulesMu.Lock()
		defer c.rulesMu.Unlock()
		for _, rule := range c.store.Get().Rules {
			if rule.Schema == name {
				writeError(w, 409, "in_use", "rule "+rule.ID+" uses this schema")
				return
			}
		}
		err := c.schemas.Delete(name, saveSchemas)
		switch {
		case errors.Is(err, errNoSchema):
			fail(w, notFound("schema"))
		case err != nil:
			fail(w, err)
		default:
			w.WriteHeader(204)
		}
	})

	list("/api/delayed", func() any { return c.engine.delayed.List() })
	handle("DELETE /api/delayed/{id}", func(w http.ResponseWriter, r *http.Request) {
		id, err := strconv.ParseUint(r.PathValue("id"), 10, 64)
		if err != nil || !c.engine.delayed.remove(id) {
			fail(w, notFound("delayed message"))
			return
		}
		w.WriteHeader(204)
	})

	list("/api/rewrites", func() any { return append([]Rewrite{}, c.store.Get().Rewrites...) })
	setRewrites := func() { _ = c.engine.SetRewrites(c.store.Get().Rewrites) }
	handle("POST /api/rewrites", func(w http.ResponseWriter, r *http.Request) {
		x, ok := read[Rewrite](w, r)
		if !ok {
			return
		}
		if x.ID == "" {
			x.ID = newID("rewrite-")
		}
		if _, err := compileRewrite(x); err != nil {
			fail(w, err)
			return
		}
		if c.update(w, 201, func(s *State) error {
			if slices.ContainsFunc(s.Rewrites, func(o Rewrite) bool { return o.ID == x.ID }) {
				return httpError{409, "name_taken", "a rewrite with this id already exists"}
			}
			s.Rewrites = append(s.Rewrites, x)
			return nil
		}, setRewrites) {
			writeJSON(w, 201, x)
		}
	})
	handle("DELETE /api/rewrites/{id}", func(w http.ResponseWriter, r *http.Request) {
		c.update(w, 204, func(s *State) error {
			n := len(s.Rewrites)
			s.Rewrites = slices.DeleteFunc(s.Rewrites, func(o Rewrite) bool { return o.ID == r.PathValue("id") })
			if n == len(s.Rewrites) {
				return notFound("rewrite")
			}
			return nil
		}, setRewrites)
	})

	list("/api/auto-subscribe", func() any { return append([]AutoSub{}, c.store.Get().Auto...) })
	handle("PUT /api/auto-subscribe", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[[]AutoSub](w, r)
		if !ok {
			return
		}
		if len(next) > 32 {
			fail(w, errors.New("at most 32 auto-subscriptions"))
			return
		}
		for _, a := range next {
			plain := strings.NewReplacer("${clientid}", "c", "${username}", "u").Replace(a.Topic)
			if !validFilter(plain) || a.QoS < 0 || a.QoS > 2 {
				fail(w, errors.New("each needs a topic filter and a QoS of 0, 1 or 2"))
				return
			}
		}
		if c.update(w, 200, func(s *State) error { s.Auto = next; return nil }, c.PushPolicy) {
			writeJSON(w, 200, next)
		}
	})

	list("/api/banned", func() any { return append([]Ban{}, c.store.Get().Banned...) })
	handle("POST /api/banned", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct {
			Ban
			Seconds int64 `json:"seconds"`
		}](w, r)
		if !ok {
			return
		}
		if err := in.Ban.validate(); err != nil || in.Seconds < 0 {
			fail(w, errors.Join(errors.New("invalid ban"), err))
			return
		}
		if in.Seconds > 0 {
			in.Until = time.Now().Unix() + in.Seconds
		}
		if c.update(w, 201, func(s *State) error {
			s.Banned = slices.DeleteFunc(s.Banned, func(b Ban) bool { return b.By == in.By && b.Value == in.Value })
			s.Banned = append(s.Banned, in.Ban)
			return nil
		}, c.PushPolicy) {
			writeJSON(w, 201, in.Ban)
		}
	})
	handle("DELETE /api/banned/{by}/{value}", func(w http.ResponseWriter, r *http.Request) {
		c.update(w, 204, func(s *State) error {
			n := len(s.Banned)
			s.Banned = slices.DeleteFunc(s.Banned, func(b Ban) bool { return b.By == r.PathValue("by") && b.Value == r.PathValue("value") })
			if n == len(s.Banned) {
				return notFound("ban")
			}
			return nil
		}, c.PushPolicy)
	})

	handle("POST /api/clients/{id}/kick", func(w http.ResponseWriter, r *http.Request) {
		found, err := c.broker.Kick(r.PathValue("id"))
		switch {
		case err != nil:
			writeError(w, 503, "broker_unavailable", "the broker is not answering")
		case !found:
			writeError(w, 404, "not_found", "this client is not connected")
		default:
			w.WriteHeader(204)
		}
	})

	list("/api/auth", func() any { return publicBackends(c.store.Get().Auth) })
	handle("PUT /api/auth", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[[]Backend](w, r)
		if !ok {
			return
		}
		if c.update(w, 200, func(s *State) error {
			restoreSecrets(next, s.Auth)
			for _, b := range next {
				if err := b.validate(); err != nil {
					return err
				}
			}
			s.Auth = next
			return nil
		}, nil) {
			writeJSON(w, 200, publicBackends(next))
		}
	})
	list("/api/auth/users", func() any {
		out := []map[string]string{}
		for _, u := range c.store.Get().Users {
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
		hash, err := hashPassword(in.Password)
		if err != nil {
			fail(w, err)
			return
		}
		if c.update(w, 201, func(s *State) error {
			s.Users = slices.DeleteFunc(s.Users, func(u User) bool { return u.Username == in.Username })
			s.Users = append(s.Users, User{in.Username, hash})
			return nil
		}, nil) {
			writeJSON(w, 201, map[string]string{"username": in.Username})
		}
	})
	handle("DELETE /api/auth/users/{name}", func(w http.ResponseWriter, r *http.Request) {
		c.update(w, 204, func(s *State) error {
			n := len(s.Users)
			s.Users = slices.DeleteFunc(s.Users, func(u User) bool { return u.Username == r.PathValue("name") })
			if n == len(s.Users) {
				return notFound("user")
			}
			return nil
		}, nil)
	})

	// The broker takes its access rules when it starts, so a change waits for
	// "apply", which restarts it.
	acl := func() any {
		s := c.store.Get()
		if s.ACL.Rules == nil {
			s.ACL.Rules = []ACLRule{}
		}
		pending := s.ACL.Fallback != s.AppliedFrom.Fallback || !slices.Equal(s.ACL.Rules, s.AppliedFrom.Rules)
		return map[string]any{"fallback": s.ACL.Fallback, "rules": s.ACL.Rules, "pending": pending, "applied_rules": len(s.Applied.Rules)}
	}
	list("/api/acl", acl)
	handle("PUT /api/acl", func(w http.ResponseWriter, r *http.Request) {
		next, ok := read[ACL](w, r)
		if !ok {
			return
		}
		if err := next.validate(); err != nil {
			fail(w, err)
			return
		}
		if c.update(w, 200, func(s *State) error { s.ACL = next; return nil }, nil) {
			writeJSON(w, 200, acl())
		}
	})
	handle("POST /api/acl/apply", func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), testTimeout)
		defer cancel()
		extra, err := c.auth.loadBackendRules(ctx, c.store.Get().Auth)
		if err != nil {
			writeError(w, 502, "connection_failed", err.Error())
			return
		}
		if c.update(w, 200, func(s *State) error {
			s.Applied = ACL{s.ACL.Fallback, append(slices.Clone(s.ACL.Rules), extra...)}
			s.AppliedFrom = s.ACL
			return s.Applied.validate()
		}, c.broker.Restart) {
			writeJSON(w, 200, acl())
		}
	})
}
