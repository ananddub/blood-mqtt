package main

// The live log tracer and the slow subscriber monitor. The broker does not
// report connects or subscriptions as events, so both learn them by looking at
// its client list every couple of seconds.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxTraces    = 10
	traceKeep    = 500
	previewBytes = 256
	sampleEvery  = 2 * time.Second
	slowInflight = 16
)

type TraceEntry struct {
	Seq      uint64 `json:"seq"`
	Time     int64  `json:"time"` // ms
	Event    string `json:"event"`
	ClientID string `json:"client_id,omitempty"`
	Topic    string `json:"topic,omitempty"`
	QoS      byte   `json:"qos"`
	Size     int    `json:"size"`
	Detail   string `json:"detail,omitempty"`
}

// Trace follows one client id, one topic filter, or both.
type Trace struct {
	ID       string `json:"id"`
	ClientID string `json:"client_id,omitempty"`
	Topic    string `json:"topic,omitempty"`
	Started  int64  `json:"started"` // ms
	Total    uint64 `json:"total"`

	entries []TraceEntry
}

func (t *Trace) wants(clientID, topic string) bool {
	return (t.ClientID == "" || t.ClientID == clientID) &&
		(t.Topic == "" || (topic != "" && topicMatches(t.Topic, topic)))
}

type Tracer struct {
	mu     sync.Mutex
	traces []*Trace
	seq    uint64
}

func (tr *Tracer) Start(clientID, topic string) (Trace, error) {
	if clientID == "" && topic == "" {
		return Trace{}, errors.New("give a client_id, a topic filter or both")
	}
	if len(clientID) > 512 || (topic != "" && !validFilter(topic)) {
		return Trace{}, errors.New("invalid client_id or topic filter")
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.traces) >= maxTraces {
		return Trace{}, errors.New("stop a trace first: at most " + strconv.Itoa(maxTraces) + " run at once")
	}
	t := &Trace{ID: newID("trace-"), ClientID: clientID, Topic: topic, Started: time.Now().UnixMilli()}
	tr.traces = append(tr.traces, t)
	return *t, nil
}

func (tr *Tracer) Stop(id string) bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	n := len(tr.traces)
	tr.traces = slices.DeleteFunc(tr.traces, func(t *Trace) bool { return t.ID == id })
	return len(tr.traces) < n
}

func (tr *Tracer) List() []Trace {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	out := []Trace{}
	for _, t := range tr.traces {
		out = append(out, *t)
	}
	return out
}

// Entries is a trace's ring buffer after seq, oldest first.
func (tr *Tracer) Entries(id string, after uint64) ([]TraceEntry, bool) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, t := range tr.traces {
		if t.ID != id {
			continue
		}
		out := []TraceEntry{}
		for _, e := range t.entries {
			if e.Seq > after {
				out = append(out, e)
			}
		}
		return out, true
	}
	return nil, false
}

// Record adds e to every trace that follows it.
func (tr *Tracer) Record(e TraceEntry) {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	for _, t := range tr.traces {
		if !t.wants(e.ClientID, e.Topic) {
			continue
		}
		tr.seq++
		e.Seq = tr.seq
		if e.Time == 0 {
			e.Time = time.Now().UnixMilli()
		}
		if len(t.entries) >= traceKeep {
			t.entries = slices.Delete(t.entries, 0, 1)
		}
		t.entries = append(t.entries, e)
		t.Total++
	}
}

func (tr *Tracer) active() bool {
	tr.mu.Lock()
	defer tr.mu.Unlock()
	return len(tr.traces) > 0
}

// Publish records one message the broker reported.
func (tr *Tracer) Publish(m Message) {
	if !tr.active() {
		return
	}
	preview := strings.ToValidUTF8(string(m.Payload[:min(len(m.Payload), previewBytes)]), "\uFFFD")
	tr.Record(TraceEntry{Event: "publish", ClientID: m.ClientID, Topic: m.Topic, QoS: m.QoS, Size: len(m.Payload), Detail: preview})
}

// seenClient is what the monitor reads of the broker's client list.
type seenClient struct {
	ClientID      string `json:"client_id"`
	Username      string `json:"username"`
	Queued        uint64 `json:"queued"`
	Inflight      uint64 `json:"inflight"`
	Subscriptions []struct {
		Filter string `json:"filter"`
	} `json:"subscriptions"`
}

type brokerSample struct {
	Connections uint64       `json:"connections"`
	Sessions    uint64       `json:"sessions"`
	Retained    uint64       `json:"retained"`
	MessagesIn  uint64       `json:"messages_in"`
	MessagesOut uint64       `json:"messages_out"`
	Dropped     uint64       `json:"events_dropped"`
	Clients     []seenClient `json:"clients"`
}

// SlowClient is a connection whose messages are backing up.
type SlowClient struct {
	ClientID   string `json:"client_id"`
	Username   string `json:"username"`
	Queued     uint64 `json:"queued"`
	Inflight   uint64 `json:"inflight"`
	PeakQueued uint64 `json:"peak_queued"`
	Since      int64  `json:"since"` // ms
	// Seconds the backlog has lasted without clearing.
	BacklogSeconds float64 `json:"backlog_seconds"`
	Active         bool    `json:"active"`
}

type Monitor struct {
	tracer *Tracer

	mu    sync.Mutex
	known map[string]seenClient
	slow  map[string]*SlowClient
	// behind counts consecutive samples with a backlog.
	behind map[string]int
	last   brokerSample
}

func newMonitor(t *Tracer) *Monitor {
	return &Monitor{tracer: t, known: map[string]seenClient{}, slow: map[string]*SlowClient{}, behind: map[string]int{}}
}

func filters(c seenClient) []string {
	out := make([]string, len(c.Subscriptions))
	for i, s := range c.Subscriptions {
		out[i] = s.Filter
	}
	slices.Sort(out)
	return out
}

// Observe takes the next sample.
func (mo *Monitor) Observe(s brokerSample, now time.Time) {
	mo.mu.Lock()
	defer mo.mu.Unlock()
	next := map[string]seenClient{}
	for _, c := range s.Clients {
		if c.ClientID == "" {
			continue
		}
		next[c.ClientID] = c
		mo.backlog(c, now)
	}
	for id, c := range mo.slow {
		if _, here := next[id]; !here {
			c.Active = false
			delete(mo.behind, id)
		}
		// A recovered or departed client is listed for ten minutes more.
		if !c.Active && now.UnixMilli()-c.Since > (10*time.Minute).Milliseconds()+int64(c.BacklogSeconds*1000) {
			delete(mo.slow, id)
		}
	}
	if mo.tracer.active() {
		mo.changes(next)
	}
	mo.known, mo.last = next, s
}

func (mo *Monitor) backlog(c seenClient, now time.Time) {
	id := c.ClientID
	if c.Queued == 0 && c.Inflight < slowInflight {
		delete(mo.behind, id)
		if s := mo.slow[id]; s != nil {
			s.Active, s.Queued, s.Inflight = false, c.Queued, c.Inflight
		}
		return
	}
	// One busy instant is not slowness.
	if mo.behind[id]++; mo.behind[id] < 2 {
		return
	}
	s := mo.slow[id]
	if s == nil || !s.Active {
		if s == nil && len(mo.slow) >= 1000 {
			return
		}
		s = &SlowClient{ClientID: id, Since: now.Add(-sampleEvery).UnixMilli(), Active: true}
		mo.slow[id] = s
	}
	s.Username, s.Queued, s.Inflight = c.Username, c.Queued, c.Inflight
	s.PeakQueued = max(s.PeakQueued, c.Queued)
	s.BacklogSeconds = float64(now.UnixMilli()-s.Since) / 1000
}

// changes tells the tracer who came, went and changed subscriptions.
func (mo *Monitor) changes(next map[string]seenClient) {
	event := func(kind, id, detail, topic string) {
		mo.tracer.Record(TraceEntry{Event: kind, ClientID: id, Topic: topic, Detail: detail})
	}
	for id, c := range next {
		old, was := mo.known[id]
		if !was {
			event("connected", id, c.Username, "")
		}
		for _, f := range filters(c) {
			if !slices.Contains(filters(old), f) {
				event("subscribed", id, "", f)
			}
		}
		for _, f := range filters(old) {
			if !slices.Contains(filters(c), f) {
				event("unsubscribed", id, "", f)
			}
		}
	}
	for id, c := range mo.known {
		if _, here := next[id]; !here {
			event("disconnected", id, c.Username, "")
		}
	}
}

// Slow is worst first: current backlogs, then recent ones.
func (mo *Monitor) Slow() []SlowClient {
	mo.mu.Lock()
	defer mo.mu.Unlock()
	out := []SlowClient{}
	for _, c := range mo.slow {
		out = append(out, *c)
	}
	slices.SortFunc(out, func(a, b SlowClient) int {
		if a.Active != b.Active {
			if a.Active {
				return -1
			}
			return 1
		}
		if a.PeakQueued != b.PeakQueued {
			return int(min(b.PeakQueued, 1<<31)) - int(min(a.PeakQueued, 1<<31))
		}
		return strings.Compare(a.ClientID, b.ClientID)
	})
	return out
}

func (mo *Monitor) Sample() brokerSample {
	mo.mu.Lock()
	defer mo.mu.Unlock()
	return mo.last
}

// Run samples the broker until ctx ends.
func (mo *Monitor) Run(ctx context.Context, get func(context.Context) ([]byte, error)) {
	tick := time.NewTicker(sampleEvery)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			c, cancel := context.WithTimeout(ctx, sampleEvery)
			raw, err := get(c)
			cancel()
			var s brokerSample
			if err == nil && json.Unmarshal(raw, &s) == nil {
				mo.Observe(s, now)
			}
		}
	}
}

func (mo *Monitor) routes(handle func(string, http.HandlerFunc)) {
	handle("GET /api/traces", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, mo.tracer.List()) })
	handle("POST /api/traces", func(w http.ResponseWriter, r *http.Request) {
		in, ok := read[struct {
			ClientID string `json:"client_id"`
			Topic    string `json:"topic"`
		}](w, r)
		if !ok {
			return
		}
		t, err := mo.tracer.Start(in.ClientID, in.Topic)
		if err != nil {
			fail(w, err)
			return
		}
		writeJSON(w, 201, t)
	})
	handle("GET /api/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		after, _ := strconv.ParseUint(r.URL.Query().Get("after"), 10, 64)
		entries, ok := mo.tracer.Entries(r.PathValue("id"), after)
		if !ok {
			fail(w, notFound("trace"))
			return
		}
		writeJSON(w, 200, entries)
	})
	handle("DELETE /api/traces/{id}", func(w http.ResponseWriter, r *http.Request) {
		if !mo.tracer.Stop(r.PathValue("id")) {
			fail(w, notFound("trace"))
			return
		}
		w.WriteHeader(204)
	})
	handle("GET /api/slow-subscribers", func(w http.ResponseWriter, _ *http.Request) { writeJSON(w, 200, mo.Slow()) })
}
