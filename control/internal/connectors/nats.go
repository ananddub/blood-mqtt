package connectors

import (
	"context"
	"errors"
	"strings"
	"sync"

	nats "github.com/nats-io/nats.go"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

// natsSink publishes core NATS to prefix.a.b for topic a/b, over one shared,
// self-reconnecting connection.
type natsSink struct {
	cfg config.Bridge

	mu     sync.Mutex
	conn   *nats.Conn
	closed bool
}

var subjectChars = strings.NewReplacer(".", "_", "/", ".", " ", "_", "*", "_", ">", "_", "\t", "_", "\r", "_", "\n", "_")

func natsSubject(prefix, topic string) string {
	levels := strings.Split(subjectChars.Replace(topic), ".")
	for i, l := range levels {
		if l == "" {
			levels[i] = "_"
		}
	}
	return joinPrefix(prefix, ".", strings.Join(levels, "."))
}

func (n *natsSink) connect(ctx context.Context) (*nats.Conn, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.closed {
		return nil, errors.New("the bridge is closed")
	}
	if n.conn != nil && !n.conn.IsClosed() {
		return n.conn, nil
	}
	c, err := nats.Connect(n.cfg.URL, nats.Name("blood-mqtt/"+n.cfg.Name), nats.Timeout(remaining(ctx)),
		nats.MaxReconnects(-1), nats.ReconnectBufSize(-1))
	if err != nil {
		return nil, err
	}
	n.conn = c
	return c, nil
}

// Send flushes, so that success means the server has the message.
func (n *natsSink) Send(ctx context.Context, m types.Message) error {
	c, err := n.connect(ctx)
	if err != nil {
		return err
	}
	if err := c.Publish(natsSubject(n.cfg.Target, m.Topic), m.Payload); err != nil {
		return err
	}
	return c.FlushWithContext(ctx)
}

func (n *natsSink) Check(ctx context.Context) error {
	c, err := n.connect(ctx)
	if err != nil {
		return err
	}
	return c.FlushWithContext(ctx)
}

func (n *natsSink) Close() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.closed = true
	if n.conn != nil {
		n.conn.Close()
	}
}
