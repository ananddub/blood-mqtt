package observability

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"blood-mqtt/control/internal/types"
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
		(t.Topic == "" || (topic != "" && types.TopicMatches(t.Topic, topic)))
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
	if len(clientID) > 512 || (topic != "" && !types.ValidFilter(topic)) {
		return Trace{}, errors.New("invalid client_id or topic filter")
	}
	tr.mu.Lock()
	defer tr.mu.Unlock()
	if len(tr.traces) >= maxTraces {
		return Trace{}, errors.New("stop a trace first: at most " + strconv.Itoa(maxTraces) + " run at once")
	}
	t := &Trace{ID: types.NewID("trace-"), ClientID: clientID, Topic: topic, Started: time.Now().UnixMilli()}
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
func (tr *Tracer) Publish(m types.Message) {
	if !tr.active() {
		return
	}
	preview := strings.ToValidUTF8(string(m.Payload[:min(len(m.Payload), previewBytes)]), "\uFFFD")
	tr.Record(TraceEntry{Event: "publish", ClientID: m.ClientID, Topic: m.Topic, QoS: m.QoS, Size: len(m.Payload), Detail: preview})
}
