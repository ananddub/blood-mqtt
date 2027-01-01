// Package rules is the SQL rule engine, with schemas, rewrites and delayed publish.
package rules

import (
	"encoding/json"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"blood-mqtt/control/internal/types"
)

var placeholder = regexp.MustCompile(`\$\{([^}]*)\}`)

// render fills a template from the selected fields, then from the message.
func render(tmpl string, out map[string]any, e *env, extra map[string]string) string {
	return placeholder.ReplaceAllStringFunc(tmpl, func(m string) string {
		name := m[2 : len(m)-1]
		if v, ok := extra[name]; ok {
			return v
		}
		parts := strings.Split(name, ".")
		if v, ok := out[parts[0]]; ok {
			for _, k := range parts[1:] {
				m, _ := v.(map[string]any)
				v = m[k]
			}
			return text(v)
		}
		p := path{}
		for _, k := range parts {
			p.parts = append(p.parts, k)
		}
		v, _ := p.eval(e)
		return text(v)
	})
}

// outputPayload is what an action sends when it has no payload template: the
// payload as received for SELECT *, else the selected fields as JSON.
func outputPayload(q *Query, out map[string]any, e *env) []byte {
	if q.all && q.each == nil && len(q.columns) == 0 {
		return e.msg.Payload
	}
	b, err := json.Marshal(out)
	if err != nil {
		return e.msg.Payload
	}
	return b
}

// bridgeSink is what the engine needs of the bridges.
type bridgeSink interface {
	Deliver(name string, m types.Message) error
	Publish(m types.Message)
}

// Engine applies rewrites, delayed publishing and rules to what clients publish.
type Engine struct {
	bridges bridgeSink
	schemas *Schemas
	// permitted says whether the access rules let a client publish.
	Permitted func(username, clientID, topic string) bool
	Username  func(clientID string) string
	Banned    func(clientID string) bool

	mu       sync.RWMutex
	rules    []compiledRule
	rewrites []compiledRewrite

	out        chan types.Outgoing
	outDropped atomic.Uint64
	Delayed    *Delayed
}

func NewEngine(bridges bridgeSink, schemas *Schemas, publish func(types.Outgoing) error) *Engine {
	e := &Engine{
		bridges: bridges, schemas: schemas,
		Permitted: func(string, string, string) bool { return true },
		Username:  func(string) string { return "" },
		Banned:    func(string) bool { return false },
		out:       make(chan types.Outgoing, 4096),
	}
	e.Delayed = newDelayed(e.fire)
	// One publisher, so republished messages keep their order.
	go func() {
		for m := range e.out {
			if err := publish(m); err != nil {
				e.outDropped.Add(1)
				log.Printf("republish to the broker failed: %v", err)
			}
		}
	}()
	return e
}

func (e *Engine) republish(m types.Outgoing) bool {
	select {
	case e.out <- m:
		return true
	default:
		e.outDropped.Add(1)
		return false
	}
}

// SetRules compiles and installs rules, keeping the counts of those that stay.
// An open window stays too while its statement, schema and enabled state do;
// otherwise its messages are dropped unsent.
func (e *Engine) SetRules(list []Rule) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	next := make([]compiledRule, 0, len(list))
	for _, r := range list {
		c, err := compileRule(r)
		if err != nil {
			return fmt.Errorf("rule %q: %w", r.ID, err)
		}
		next = append(next, c)
	}
	old := map[string]compiledRule{}
	for _, o := range e.rules {
		old[o.ID] = o
	}
	for i := range next {
		c := &next[i]
		o, found := old[c.ID]
		if found {
			c.stats = o.stats
		} else {
			c.stats = &ruleStats{}
		}
		switch {
		case c.query.window == nil || !c.Enabled:
		case found && o.window != nil && o.SQL == c.SQL && o.Schema == c.Schema:
			c.window = o.window
			delete(old, c.ID)
			c.window.setRule(*c)
		default:
			c.window = &window{spec: *c.query.window, rule: *c, emit: e.emitWindow}
		}
	}
	for _, o := range old {
		if o.window != nil {
			o.window.close()
		}
	}
	e.rules = next
	return nil
}

// StopWindows drops the open windows and their timers.
func (e *Engine) StopWindows() {
	e.mu.RLock()
	defer e.mu.RUnlock()
	for _, r := range e.rules {
		if r.window != nil {
			r.window.close()
		}
	}
}

func (e *Engine) SetRewrites(list []Rewrite) error {
	next := make([]compiledRewrite, 0, len(list))
	for _, r := range list {
		c, err := compileRewrite(r)
		if err != nil {
			return fmt.Errorf("rewrite %q: %w", r.ID, err)
		}
		next = append(next, c)
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	e.rewrites = next
	return nil
}

// Handle takes one message of the broker's feed.
func (e *Engine) Handle(m types.Message) {
	// Bridges with a topic filter see everything, including what we republish.
	e.bridges.Publish(m)
	// What we publish ourselves has no client, and is not run through again.
	if m.ClientID == "" || e.Banned(m.ClientID) {
		return
	}
	if rest, ok := strings.CutPrefix(m.Topic, "$delayed/"); ok {
		e.schedule(m, rest)
		return
	}
	e.process(m)
}

func (e *Engine) schedule(m types.Message, rest string) {
	secs, topic, ok := strings.Cut(rest, "/")
	n, err := strconv.ParseUint(secs, 10, 32)
	if !ok || err != nil || n > maxDelaySeconds || !types.ValidTopicName(topic) || strings.HasPrefix(topic, "$") {
		e.Delayed.refused.Add(1)
		return
	}
	// The broker judged the $delayed name; the real topic is judged here.
	name := e.Username(m.ClientID)
	if !e.Permitted(name, m.ClientID, topic) {
		e.Delayed.refused.Add(1)
		return
	}
	m.Topic, m.Username = topic, name
	e.Delayed.add(m, time.Duration(n)*time.Second)
}

// fire publishes a delayed message that has come due.
func (e *Engine) fire(m types.Message) {
	e.process(m)
	e.republish(types.Outgoing{Topic: m.Topic, Payload: m.Payload, QoS: int(m.QoS)})
}

// process applies the first matching rewrite, then the rules.
func (e *Engine) process(m types.Message) {
	e.mu.RLock()
	rules, rewrites := e.rules, e.rewrites
	e.mu.RUnlock()
	for _, r := range rewrites {
		to, ok := r.rewrite(m.Topic)
		if !ok {
			continue
		}
		if m.Username == "" {
			m.Username = e.Username(m.ClientID)
		}
		if e.Permitted(m.Username, m.ClientID, to) {
			m.Topic = to
			e.republish(types.Outgoing{Topic: to, Payload: m.Payload, QoS: int(m.QoS)})
		}
		break
	}
	var ev *env
	for _, r := range rules {
		if !r.Enabled || !slices.ContainsFunc(r.query.From, func(f string) bool { return types.TopicMatches(f, m.Topic) }) {
			continue
		}
		if ev == nil {
			ev = &env{msg: m, username: m.Username, now: time.Now(), schemas: e.schemas}
		}
		if ev.username == "" && (r.query.usesUsername || r.query.all) {
			ev.username = e.Username(m.ClientID)
		}
		e.apply(r, ev)
	}
}

func (e *Engine) apply(r compiledRule, ev *env) {
	r.stats.matched.Add(1)
	var results []result
	var ok bool
	var err error
	if r.window != nil {
		ok, err = r.query.matches(ev)
	} else {
		results, err = r.query.Run(ev)
		ok = len(results) > 0
	}
	if err != nil {
		r.stats.errors.Add(1)
		r.stats.note(err.Error())
		return
	}
	if !ok {
		return
	}
	if r.Schema != "" {
		if _, err := e.schemas.Decode(r.Schema, ev.msg.Payload); err != nil {
			r.stats.invalid.Add(1)
			r.stats.note("schema " + r.Schema + ": " + firstLine(err.Error()))
			return
		}
	}
	r.stats.passed.Add(1)
	if r.window != nil {
		r.window.add(snapshot(ev))
		return
	}
	for _, res := range results {
		s := snapshot(res.env)
		for _, a := range r.Actions {
			e.act(r, a, res.out, s, nil)
		}
	}
}

// snapshot is a copy of ev to keep: fallbacks and windows run later, on other
// goroutines, so the payload is decoded now and only read afterwards.
func snapshot(ev *env) *env {
	ev.payload()
	s := *ev
	s.msg.Span = nil
	return &s
}

// emitWindow runs the actions for what a window gathered.
func (e *Engine) emitWindow(r compiledRule, rows []*env) {
	results, err := r.query.aggregateRows(rows)
	if err != nil {
		r.stats.errors.Add(1)
		r.stats.note(err.Error())
		return
	}
	for _, res := range results {
		for _, a := range r.Actions {
			e.act(r, a, res.out, res.env, nil)
		}
	}
}

func firstLine(s string) string {
	s, _, _ = strings.Cut(s, "\n")
	return s
}

// act runs one action. failure is set while running a fallback, whose own
// failures do not fall back again.
func (e *Engine) act(r compiledRule, a Action, out map[string]any, ev *env, failure map[string]string) {
	var payload []byte
	if a.Payload != "" {
		payload = []byte(render(a.Payload, out, ev, failure))
	} else {
		payload = outputPayload(r.query, out, ev)
	}
	switch a.Type {
	case "republish":
		topic := render(a.Topic, out, ev, failure)
		if !types.ValidTopicName(topic) || strings.HasPrefix(topic, "$delayed/") {
			r.stats.failed.Add(1)
			r.stats.note("republish: the topic template gave an invalid topic")
		} else if e.republish(types.Outgoing{Topic: topic, Payload: payload, QoS: a.QoS, Retain: a.Retain}) {
			r.stats.ok.Add(1)
		} else {
			r.stats.failed.Add(1)
			r.stats.note("republish: the queue is full")
		}
	case "bridge":
		failed := func(reason string) {
			r.stats.failed.Add(1)
			r.stats.note(a.Bridge + ": " + reason)
			if failure != nil {
				return
			}
			for _, f := range r.Fallback {
				r.stats.fallback.Add(1)
				e.act(r, f, out, ev, map[string]string{"error": reason, "bridge": a.Bridge})
			}
		}
		msg := ev.msg
		msg.Payload = payload
		msg.Done = func(err string) {
			if err == "" {
				r.stats.ok.Add(1)
			} else {
				failed(err)
			}
		}
		if err := e.bridges.Deliver(a.Bridge, msg); err != nil {
			failed(err.Error())
		}
	}
}

// RuleView is a rule with its counts.
type RuleView struct {
	Rule
	Matched   uint64 `json:"matched"`
	Passed    uint64 `json:"passed"`
	Errors    uint64 `json:"errors"`
	Invalid   uint64 `json:"invalid"`
	Succeeded uint64 `json:"succeeded"`
	Failed    uint64 `json:"failed"`
	Fallbacks uint64 `json:"fallbacks"`
	LastError string `json:"last_error,omitempty"`
}

func (e *Engine) Views() []RuleView {
	e.mu.RLock()
	defer e.mu.RUnlock()
	out := make([]RuleView, len(e.rules))
	for i, r := range e.rules {
		s := r.stats
		out[i] = RuleView{Rule: r.Rule, Matched: s.matched.Load(), Passed: s.passed.Load(), Errors: s.errors.Load(),
			Invalid: s.invalid.Load(), Succeeded: s.ok.Load(), Failed: s.failed.Load(), Fallbacks: s.fallback.Load()}
		if p := s.lastError.Load(); p != nil {
			out[i].LastError = *p
		}
	}
	return out
}
