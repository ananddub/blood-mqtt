package rules

import (
	"slices"
	"strconv"
	"sync"
	"sync/atomic"
	"time"

	"blood-mqtt/control/internal/types"
)

const (
	maxDelaySeconds = 30 * 24 * 3600
	maxDelayed      = 10_000
	maxDelayedBytes = 64 << 20
)

// Delayed holds messages until they are due. It is in memory only.
type Delayed struct {
	fire    func(types.Message)
	refused atomic.Uint64

	mu    sync.Mutex
	next  uint64
	bytes int
	items map[uint64]*delayedItem
}

type delayedItem struct {
	msg   types.Message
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

func newDelayed(fire func(types.Message)) *Delayed {
	return &Delayed{fire: fire, items: map[uint64]*delayedItem{}}
}

func (d *Delayed) add(m types.Message, after time.Duration) {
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
		if d.Remove(id) {
			d.fire(m)
		}
	})
}

func (d *Delayed) Remove(id uint64) bool {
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

// Clear drops every waiting message.
func (d *Delayed) Clear() {
	d.mu.Lock()
	defer d.mu.Unlock()
	for _, item := range d.items {
		item.timer.Stop()
	}
	clear(d.items)
	d.bytes = 0
}
