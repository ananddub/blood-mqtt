// Package connectors delivers messages to external sinks.
package connectors

import (
	"context"
	"errors"
	"hash/fnv"
	"log"
	"sync"
	"sync/atomic"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/redact"
	"blood-mqtt/control/internal/types"
)

type bridge struct {
	cfg    config.Bridge
	conn   Connector
	queues [workers]chan types.Message
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	spans func(ref *types.SpanRef, name, kind, failure string, began time.Time)

	matched, forwarded, failed, dropped, unsupported atomic.Uint64
	lastError                                        atomic.Pointer[string]
}

func startBridge(cfg config.Bridge, conn Connector) *bridge {
	return startTraced(cfg, conn, nil)
}

func startTraced(cfg config.Bridge, conn Connector, spans func(*types.SpanRef, string, string, string, time.Time)) *bridge {
	b := &bridge{cfg: cfg, conn: conn, spans: spans}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	for i := range b.queues {
		b.queues[i] = make(chan types.Message, QueueDepth)
		b.wg.Add(1)
		go b.run(b.queues[i])
	}
	return b
}

// enqueue never blocks. One topic always goes to one worker, which keeps
// per-topic order.
func (b *bridge) enqueue(m types.Message) {
	h := fnv.New32a()
	h.Write([]byte(m.Topic))
	b.matched.Add(1)
	select {
	case b.queues[h.Sum32()%workers] <- m:
	default:
		b.dropped.Add(1)
		m.Report("the queue is full")
	}
}

func (b *bridge) run(q chan types.Message) {
	defer b.wg.Done()
	for {
		select {
		case <-b.ctx.Done():
			return
		case m := <-q:
			b.deliver(m)
		}
	}
}

func (b *bridge) deliver(m types.Message) {
	if m.Span != nil && b.spans != nil {
		began, done := time.Now(), m.Done
		m.Done = func(failure string) {
			b.spans(m.Span, b.cfg.Name, b.cfg.Kind, failure, began)
			if done != nil {
				done(failure)
			}
		}
	}
	var err error
	for i := 0; i < attempts; i++ {
		ctx, cancel := context.WithTimeout(b.ctx, sendTimeout)
		err = b.conn.Send(ctx, m)
		cancel()
		if err == nil {
			b.forwarded.Add(1)
			b.lastError.Store(nil)
			m.Report("")
			return
		}
		var p permanent
		if errors.As(err, &p) || b.ctx.Err() != nil {
			break
		}
		if i+1 < attempts {
			select {
			case <-b.ctx.Done():
			case <-time.After(time.Duration(200<<i) * time.Millisecond):
			}
		}
	}
	if errors.Is(err, errNotText) {
		b.unsupported.Add(1)
	}
	b.failed.Add(1)
	s := redact.Error(err, b.cfg.URL, b.cfg.Headers)
	if old := b.lastError.Swap(&s); old == nil || *old != s {
		log.Printf("bridge %s: %s", b.cfg.Name, s)
	}
	// A bridge being removed or shut down has not failed the message.
	if b.ctx.Err() == nil {
		m.Report(s)
	}
}

func (b *bridge) queued() (n int) {
	for _, q := range b.queues {
		n += len(q)
	}
	return
}

// stop gives queued messages until grace to leave, then cuts the rest off.
func (b *bridge) stop(grace time.Duration) {
	deadline := time.Now().Add(grace)
	for b.queued() > 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	b.cancel()
	b.wg.Wait()
	b.conn.Close()
}
