package observability

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"sync"
	"time"
)

// The live log tracer and the slow subscriber monitor. The broker does not
// report connects or subscriptions as events, so both learn them by looking at
// its client list every couple of seconds.

const (
	maxTraces    = 10
	traceKeep    = 500
	previewBytes = 256
	sampleEvery  = 2 * time.Second
	slowInflight = 16
)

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
	Tracer *Tracer

	mu    sync.Mutex
	known map[string]seenClient
	slow  map[string]*SlowClient
	// behind counts consecutive samples with a backlog.
	behind map[string]int
	last   brokerSample
}

func NewMonitor(t *Tracer) *Monitor {
	return &Monitor{Tracer: t, known: map[string]seenClient{}, slow: map[string]*SlowClient{}, behind: map[string]int{}}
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
	if mo.Tracer.active() {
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
		mo.Tracer.Record(TraceEntry{Event: kind, ClientID: id, Topic: topic, Detail: detail})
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
