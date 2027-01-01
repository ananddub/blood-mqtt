package connectors

import (
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

var (
	ErrNameTaken = errors.New("a bridge with this name already exists")
	ErrNotFound  = errors.New("there is no bridge with this name")
)

// Manager owns the live bridges and keeps the configuration file in step.
type Manager struct {
	save func([]config.Bridge) error

	mu      sync.RWMutex
	bridges []*bridge
	// Counts of deleted bridges stay in the totals.
	gone totals

	Events atomic.Uint64
	// spans, set before the broker starts, records traced deliveries.
	spans func(ref *types.SpanRef, name, kind, failure string, began time.Time)
}

type totals struct{ Matched, Forwarded, Failed, Dropped, Unsupported uint64 }

func (t *totals) add(b *bridge) {
	t.Matched += b.matched.Load()
	t.Forwarded += b.forwarded.Load()
	t.Failed += b.failed.Load()
	t.Dropped += b.dropped.Load()
	t.Unsupported += b.unsupported.Load()
}

// NewManager starts the configured bridges. Connections are made on first use,
// so an unreachable sink does not hold up startup.
func NewManager(cfgs []config.Bridge, save func([]config.Bridge) error) (*Manager, error) {
	m := &Manager{save: save}
	for _, c := range cfgs {
		conn, err := New(c)
		if err != nil {
			m.Close()
			return nil, errors.New("bridge " + c.Name + ": " + redact.Error(err, c.URL, c.Headers))
		}
		m.bridges = append(m.bridges, startBridge(c, conn))
	}
	return m, nil
}

// Trace sets the span recorder of every bridge, before any message arrives.
func (m *Manager) Trace(spans func(ref *types.SpanRef, name, kind, failure string, began time.Time)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spans = spans
	for _, b := range m.bridges {
		b.spans = spans
	}
}

// Publish hands a message to every matching bridge.
func (m *Manager) Publish(msg types.Message) {
	m.Events.Add(1)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, b := range m.bridges {
		if b.cfg.Topic != "" && types.TopicMatches(b.cfg.Topic, msg.Topic) {
			b.enqueue(msg)
		}
	}
}

// Deliver queues a message a rule routed to the named bridge.
func (m *Manager) Deliver(name string, msg types.Message) error {
	m.mu.RLock()
	i := m.index(name)
	var b *bridge
	if i >= 0 {
		b = m.bridges[i]
	}
	// Released first: a full queue reports at once, and the fallback that
	// follows delivers again.
	m.mu.RUnlock()
	if b == nil {
		return ErrNotFound
	}
	b.enqueue(msg)
	return nil
}

func (m *Manager) configs() []config.Bridge {
	out := make([]config.Bridge, len(m.bridges))
	for i, b := range m.bridges {
		out[i] = b.cfg
	}
	return out
}

func (m *Manager) index(name string) int {
	return slices.IndexFunc(m.bridges, func(b *bridge) bool { return b.cfg.Name == name })
}

// Add validates, saves and starts a bridge.
func (m *Manager) Add(cfg config.Bridge) error {
	conn, err := New(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	err = nil
	if m.index(cfg.Name) >= 0 {
		err = ErrNameTaken
	} else if serr := m.save(append(m.configs(), cfg)); serr != nil {
		err = &types.SaveError{Err: serr}
	}
	if err != nil {
		conn.Close()
		return err
	}
	m.bridges = append(m.bridges, startTraced(cfg, conn, m.spans))
	return nil
}

// Remove saves the list without name and stops that bridge.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	i := m.index(name)
	if i < 0 {
		m.mu.Unlock()
		return ErrNotFound
	}
	b := m.bridges[i]
	if err := m.save(slices.Delete(m.configs(), i, i+1)); err != nil {
		m.mu.Unlock()
		return &types.SaveError{Err: err}
	}
	m.bridges = slices.Delete(m.bridges, i, i+1)
	m.mu.Unlock()
	b.stop(0)
	m.mu.Lock()
	m.gone.add(b)
	m.mu.Unlock()
	return nil
}

// Views lists the bridges; Totals sums them.
func (m *Manager) Views() []BridgeView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]BridgeView, len(m.bridges))
	for i, b := range m.bridges {
		out[i] = viewOf(b)
	}
	return out
}

// View is one bridge by name.
func (m *Manager) View(name string) (BridgeView, bool) {
	for _, v := range m.Views() {
		if v.Name == name {
			return v, true
		}
	}
	return BridgeView{}, false
}

func (m *Manager) Totals() (t totals, count, active int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t = m.gone
	for _, b := range m.bridges {
		t.add(b)
	}
	count = len(m.bridges)
	active = count
	return
}

// Close drains and stops every bridge.
func (m *Manager) Close() {
	m.mu.Lock()
	bs := m.bridges
	m.bridges = nil
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, b := range bs {
		wg.Add(1)
		go func() { defer wg.Done(); b.stop(3 * time.Second) }()
	}
	wg.Wait()
}
