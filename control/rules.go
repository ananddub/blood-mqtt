package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

// Action is one thing a rule does with a matching message.
type Action struct {
	Type   string `json:"type"` // bridge, republish
	Bridge string `json:"bridge,omitempty"`
	// Topic and Payload are templates: ${field.path} names a selected field or
	// a message field, and ${error} and ${bridge} the failure in a fallback.
	Topic   string `json:"topic,omitempty"`
	Payload string `json:"payload,omitempty"`
	QoS     int    `json:"qos,omitempty"`
	Retain  bool   `json:"retain,omitempty"`
}

// Rule is a statement with its actions. Fallback runs when a bridge action
// gives up.
type Rule struct {
	ID       string   `json:"id"`
	SQL      string   `json:"sql"`
	Enabled  bool     `json:"enabled"`
	Schema   string   `json:"schema,omitempty"` // payloads that fail it skip the actions
	Actions  []Action `json:"actions"`
	Fallback []Action `json:"fallback,omitempty"`
}

// Rewrite republishes a matching topic under a new name.
type Rewrite struct {
	ID      string `json:"id"`
	Filter  string `json:"filter"`
	Pattern string `json:"pattern"`
	Target  string `json:"target"` // $1, $2 name groups of Pattern
}

type ruleStats struct {
	matched, passed, errors, invalid, ok, failed, fallback atomic.Uint64
	lastError                                              atomic.Pointer[string]
}

func (s *ruleStats) note(err string) { s.lastError.Store(&err) }

type compiledRule struct {
	Rule
	query  *Query
	stats  *ruleStats
	window *window // set on an enabled rule with a window
}

type compiledRewrite struct {
	Rewrite
	re *regexp.Regexp
}

func validTopicName(t string) bool {
	return t != "" && len(t) <= 65535 && !strings.ContainsAny(t, "+#\x00")
}

func compileRule(r Rule) (compiledRule, error) {
	c := compiledRule{Rule: r}
	if !bridgeName.MatchString(r.ID) || r.ID == "test" {
		return c, errors.New("the id must be 1 to 64 letters, digits, '_', '-' or '.', and not 'test'")
	}
	var err error
	if c.query, err = ParseSQL(r.SQL); err != nil {
		return c, fmt.Errorf("sql: %w", err)
	}
	if len(r.Actions) > 16 || len(r.Fallback) > 16 {
		return c, errors.New("too many actions")
	}
	for _, a := range slices.Concat(r.Actions, r.Fallback) {
		switch a.Type {
		case "bridge":
			if a.Bridge == "" {
				return c, errors.New("a bridge action needs a bridge")
			}
		case "republish":
			if a.Topic == "" || a.QoS < 0 || a.QoS > 1 {
				return c, errors.New("a republish action needs a topic and a QoS of 0 or 1")
			}
		default:
			return c, errors.New("an action is bridge or republish")
		}
	}
	return c, nil
}

func compileRewrite(r Rewrite) (compiledRewrite, error) {
	c := compiledRewrite{Rewrite: r}
	if !bridgeName.MatchString(r.ID) {
		return c, errors.New("the id must be 1 to 64 letters, digits, '_', '-' or '.'")
	}
	if !validFilter(r.Filter) {
		return c, errors.New("invalid topic filter")
	}
	re, err := regexp.Compile(r.Pattern)
	if err != nil || r.Pattern == "" {
		return c, errors.New("pattern must be a regular expression")
	}
	if r.Target == "" || strings.ContainsAny(r.Target, "+#") {
		return c, errors.New("the target must be a topic without wildcards")
	}
	c.re = re
	return c, nil
}

// rewrite gives the new topic, or false when the rule does not apply.
func (c compiledRewrite) rewrite(topic string) (string, bool) {
	if !topicMatches(c.Filter, topic) {
		return "", false
	}
	m := c.re.FindStringSubmatchIndex(topic)
	if m == nil {
		return "", false
	}
	out := string(c.re.ExpandString(nil, c.Target, topic, m))
	return out, out != topic && validTopicName(out)
}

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

// outgoing is a message the control plane wants the broker to publish.
type outgoing struct {
	Topic   string `json:"topic"`
	Payload []byte `json:"payload"`
	QoS     int    `json:"qos"`
	Retain  bool   `json:"retain"`
}

// bridgeSink is what the engine needs of the bridges.
type bridgeSink interface {
	Deliver(name string, m Message) error
	Publish(m Message)
}

// Engine applies rewrites, delayed publishing and rules to what clients publish.
type Engine struct {
	bridges bridgeSink
	schemas *Schemas
	// permitted says whether the access rules let a client publish.
	permitted func(username, clientID, topic string) bool
	username  func(clientID string) string
	banned    func(clientID string) bool

	mu       sync.RWMutex
	rules    []compiledRule
	rewrites []compiledRewrite

	out        chan outgoing
	outDropped atomic.Uint64
	delayed    *Delayed
}

func newEngine(bridges bridgeSink, schemas *Schemas, publish func(outgoing) error) *Engine {
	e := &Engine{
		bridges: bridges, schemas: schemas,
		permitted: func(string, string, string) bool { return true },
		username:  func(string) string { return "" },
		banned:    func(string) bool { return false },
		out:       make(chan outgoing, 4096),
	}
	e.delayed = newDelayed(e.fire)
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

func (e *Engine) republish(m outgoing) bool {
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
func (e *Engine) Handle(m Message) {
	// Bridges with a topic filter see everything, including what we republish.
	e.bridges.Publish(m)
	// What we publish ourselves has no client, and is not run through again.
	if m.ClientID == "" || e.banned(m.ClientID) {
		return
	}
	if rest, ok := strings.CutPrefix(m.Topic, "$delayed/"); ok {
		e.schedule(m, rest)
		return
	}
	e.process(m)
}

func (e *Engine) schedule(m Message, rest string) {
	secs, topic, ok := strings.Cut(rest, "/")
	n, err := strconv.ParseUint(secs, 10, 32)
	if !ok || err != nil || n > maxDelaySeconds || !validTopicName(topic) || strings.HasPrefix(topic, "$") {
		e.delayed.refused.Add(1)
		return
	}
	// The broker judged the $delayed name; the real topic is judged here.
	name := e.username(m.ClientID)
	if !e.permitted(name, m.ClientID, topic) {
		e.delayed.refused.Add(1)
		return
	}
	m.Topic, m.Username = topic, name
	e.delayed.add(m, time.Duration(n)*time.Second)
}

// fire publishes a delayed message that has come due.
func (e *Engine) fire(m Message) {
	e.process(m)
	e.republish(outgoing{Topic: m.Topic, Payload: m.Payload, QoS: int(m.QoS)})
}

// process applies the first matching rewrite, then the rules.
func (e *Engine) process(m Message) {
	e.mu.RLock()
	rules, rewrites := e.rules, e.rewrites
	e.mu.RUnlock()
	for _, r := range rewrites {
		to, ok := r.rewrite(m.Topic)
		if !ok {
			continue
		}
		if m.Username == "" {
			m.Username = e.username(m.ClientID)
		}
		if e.permitted(m.Username, m.ClientID, to) {
			m.Topic = to
			e.republish(outgoing{Topic: to, Payload: m.Payload, QoS: int(m.QoS)})
		}
		break
	}
	var ev *env
	for _, r := range rules {
		if !r.Enabled || !slices.ContainsFunc(r.query.From, func(f string) bool { return topicMatches(f, m.Topic) }) {
			continue
		}
		if ev == nil {
			ev = &env{msg: m, username: m.Username, now: time.Now(), schemas: e.schemas}
		}
		if ev.username == "" && (r.query.usesUsername || r.query.all) {
			ev.username = e.username(m.ClientID)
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
	s.msg.span = nil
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
		if !validTopicName(topic) || strings.HasPrefix(topic, "$delayed/") {
			r.stats.failed.Add(1)
			r.stats.note("republish: the topic template gave an invalid topic")
		} else if e.republish(outgoing{topic, payload, a.QoS, a.Retain}) {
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
		msg.done = func(err string) {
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

// ---- delayed publish ----

const (
	maxDelaySeconds = 30 * 24 * 3600
	maxDelayed      = 10_000
	maxDelayedBytes = 64 << 20
)

// Delayed holds messages until they are due. It is in memory only.
type Delayed struct {
	fire    func(Message)
	refused atomic.Uint64

	mu    sync.Mutex
	next  uint64
	bytes int
	items map[uint64]*delayedItem
}

type delayedItem struct {
	msg   Message
	due   time.Time
	timer *time.Timer
}

// DelayedView is a waiting message as the API shows it.
type DelayedView struct {
	ID       string `json:"id"`
	Topic    string `json:"topic"`
	ClientID string `json:"client_id"`
	QoS      byte   `json:"qos"`
	Size     int    `json:"size"`
	Due      int64  `json:"due"` // unix milliseconds
}

func newDelayed(fire func(Message)) *Delayed {
	return &Delayed{fire: fire, items: map[uint64]*delayedItem{}}
}

func (d *Delayed) add(m Message, after time.Duration) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.items) >= maxDelayed || d.bytes+len(m.Payload) > maxDelayedBytes {
		d.refused.Add(1)
		return
	}
	d.next++
	id := d.next
	item := &delayedItem{msg: m, due: time.Now().Add(after)}
	d.items[id], d.bytes = item, d.bytes+len(m.Payload)
	item.timer = time.AfterFunc(after, func() {
		if d.remove(id) {
			d.fire(m)
		}
	})
}

func (d *Delayed) remove(id uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	item := d.items[id]
	if item == nil {
		return false
	}
	item.timer.Stop()
	d.bytes -= len(item.msg.Payload)
	delete(d.items, id)
	return true
}

func (d *Delayed) List() []DelayedView {
	d.mu.Lock()
	defer d.mu.Unlock()
	out := make([]DelayedView, 0, len(d.items))
	for id, i := range d.items {
		out = append(out, DelayedView{strconv.FormatUint(id, 10), i.msg.Topic, i.msg.ClientID, i.msg.QoS, len(i.msg.Payload), i.due.UnixMilli()})
	}
	slices.SortFunc(out, func(a, b DelayedView) int { return int(a.Due - b.Due) })
	return out
}
