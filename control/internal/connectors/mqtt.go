package connectors

import (
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/hex"
	"errors"
	"net"
	"net/url"
	"sync"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type mqttSink struct {
	cfg  config.Bridge
	opts *mqtt.ClientOptions

	mu     sync.Mutex
	client mqtt.Client
	closed bool
}

func newMQTT(cfg config.Bridge) (Connector, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	scheme, port := "tcp", "1883"
	if u.Scheme == "mqtts" || u.Scheme == "ssl" {
		scheme, port = "ssl", "8883"
	}
	host := u.Host
	if u.Port() == "" {
		host = net.JoinHostPort(u.Hostname(), port)
	}
	opts := mqtt.NewClientOptions().AddBroker(scheme + "://" + host).
		SetConnectTimeout(sendTimeout).SetAutoReconnect(false).SetOrderMatters(false).
		SetTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12})
	if u.User != nil {
		pass, _ := u.User.Password()
		opts.SetUsername(u.User.Username()).SetPassword(pass)
	}
	return &mqttSink{cfg: cfg, opts: opts}, nil
}

func wait(ctx context.Context, t mqtt.Token) error {
	select {
	case <-t.Done():
		return t.Error()
	case <-ctx.Done():
		return ctx.Err()
	}
}

// dial connects a client with a fresh id, so that a test cannot kick the live one.
func (s *mqttSink) dial(ctx context.Context) (mqtt.Client, error) {
	id := make([]byte, 6)
	rand.Read(id)
	opts := *s.opts
	c := mqtt.NewClient(opts.SetClientID("blood-mqtt-" + hex.EncodeToString(id)))
	if err := wait(ctx, c.Connect()); err != nil {
		c.Disconnect(0)
		return nil, err
	}
	return c, nil
}

func (s *mqttSink) Send(ctx context.Context, m types.Message) error {
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return errors.New("the bridge is closed")
	}
	if s.client == nil || !s.client.IsConnectionOpen() {
		c, err := s.dial(ctx)
		if err != nil {
			s.mu.Unlock()
			return err
		}
		s.client = c
	}
	c := s.client
	s.mu.Unlock()
	return wait(ctx, c.Publish(joinPrefix(s.cfg.Target, "/", m.Topic), m.QoS, false, m.Payload))
}

func (s *mqttSink) Check(ctx context.Context) error {
	c, err := s.dial(ctx)
	if err != nil {
		return err
	}
	c.Disconnect(100)
	return nil
}

func (s *mqttSink) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
	if s.client != nil {
		s.client.Disconnect(100)
	}
}
