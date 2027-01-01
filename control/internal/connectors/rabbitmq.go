package connectors

import (
	"context"
	"errors"
	"strings"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

// rabbit publishes with confirms to an exchange (default amq.topic), the
// routing key being the MQTT topic with '.' for '/'. A small pool of channels
// shares one connection, redialled when it drops.
type rabbit struct {
	cfg config.Bridge

	mu     sync.Mutex
	conn   *amqp.Connection
	idle   []*amqp.Channel
	closed bool
}

func dialAMQP(ctx context.Context, raw string) (*amqp.Connection, error) {
	return amqp.DialConfig(raw, amqp.Config{
		Heartbeat: 10 * time.Second,
		Dial:      amqp.DefaultDial(remaining(ctx)),
	})
}

func (r *rabbit) exchange() string {
	if r.cfg.Target == "" {
		return "amq.topic"
	}
	return r.cfg.Target
}

func (r *rabbit) channel(ctx context.Context) (*amqp.Channel, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil, errors.New("the bridge is closed")
	}
	for len(r.idle) > 0 {
		ch := r.idle[len(r.idle)-1]
		r.idle = r.idle[:len(r.idle)-1]
		if !ch.IsClosed() {
			return ch, nil
		}
	}
	if r.conn == nil || r.conn.IsClosed() {
		c, err := dialAMQP(ctx, r.cfg.URL)
		if err != nil {
			return nil, err
		}
		r.conn = c
	}
	ch, err := r.conn.Channel()
	if err != nil {
		return nil, err
	}
	if err := ch.Confirm(false); err != nil {
		ch.Close()
		return nil, err
	}
	return ch, nil
}

func (r *rabbit) Send(ctx context.Context, m types.Message) error {
	ch, err := r.channel(ctx)
	if err != nil {
		return err
	}
	conf, err := ch.PublishWithDeferredConfirmWithContext(ctx, r.exchange(), strings.ReplaceAll(m.Topic, "/", "."), false, false,
		amqp.Publishing{Body: m.Payload, DeliveryMode: amqp.Persistent, Headers: amqp.Table{"mqtt_topic": m.Topic, "mqtt_qos": int32(m.QoS)}})
	if err == nil {
		var ack bool
		ack, err = conf.WaitContext(ctx)
		if err == nil && !ack {
			err = errors.New("the server did not accept the message (does the exchange exist?)")
		}
	}
	if err != nil {
		ch.Close()
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.closed {
		return nil
	}
	r.idle = append(r.idle, ch)
	return nil
}

// Check logs in and looks the exchange up, on a connection of its own.
func (r *rabbit) Check(ctx context.Context) error {
	c, err := dialAMQP(ctx, r.cfg.URL)
	if err != nil {
		return err
	}
	defer c.Close()
	ch, err := c.Channel()
	if err != nil {
		return err
	}
	return ch.ExchangeDeclarePassive(r.exchange(), "topic", true, false, false, false, nil)
}

func (r *rabbit) Close() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.closed = true
	if r.conn != nil {
		r.conn.Close()
	}
}
