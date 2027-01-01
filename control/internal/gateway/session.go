package gateway

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"

	"blood-mqtt/control/internal/types"
)

var errRefused = errors.New("the broker refused the login")

// session is an MQTT connection made on behalf of a gateway client.
type session struct {
	client mqtt.Client
	// gone counts the client out once, however the connection ends.
	gone  func()
	stats *gatewayStats
}

// dialSession logs in. receive is given every delivered message, in order; lost
// is told when the broker drops the connection (a kick, ban or restart).
func dialSession(env gatewayEnv, clientID, user, pass string, receive func(topic string, payload []byte, qos byte, retained bool), lost func()) (*session, error) {
	if env.stats.clients.Add(1) > maxGatewayClients {
		env.stats.clients.Add(-1)
		return nil, errors.New("too many gateway clients")
	}
	opts := mqtt.NewClientOptions().AddBroker("tcp://" + env.broker).SetClientID(clientID).
		SetCleanSession(true).SetAutoReconnect(false).SetConnectTimeout(5 * time.Second).
		SetWriteTimeout(5 * time.Second).SetOrderMatters(true).
		SetDefaultPublishHandler(func(_ mqtt.Client, m mqtt.Message) {
			env.stats.out.Add(1)
			receive(m.Topic(), m.Payload(), m.Qos(), m.Retained())
		})
	if user != "" {
		opts.SetUsername(user).SetPassword(pass)
	}
	s := &session{gone: sync.OnceFunc(func() { env.stats.clients.Add(-1) })}
	s.stats = env.stats
	opts.SetConnectionLostHandler(func(mqtt.Client, error) {
		s.gone()
		lost()
	})
	s.client = mqtt.NewClient(opts)
	t := s.client.Connect()
	if !t.WaitTimeout(6*time.Second) || t.Error() != nil {
		s.client.Disconnect(0)
		env.stats.clients.Add(-1)
		env.stats.refused.Add(1)
		return nil, errRefused
	}
	return s, nil
}

func (s *session) close() {
	if s.client.IsConnectionOpen() {
		s.client.Disconnect(100)
	}
	s.gone()
}

func finish(t mqtt.Token) error {
	if !t.WaitTimeout(5 * time.Second) {
		return errors.New("the broker did not answer")
	}
	return t.Error()
}

func (s *session) publish(topic string, qos byte, retain bool, payload []byte) error {
	if !types.ValidTopicName(topic) {
		return errors.New("invalid topic")
	}
	if err := finish(s.client.Publish(topic, qos, retain, payload)); err != nil {
		return err
	}
	s.stats.in.Add(1)
	return nil
}

func (s *session) subscribe(filter string, qos byte) error {
	if !types.ValidFilter(filter) {
		return errors.New("invalid topic filter")
	}
	t := s.client.Subscribe(filter, qos, nil)
	if err := finish(t); err != nil {
		return err
	}
	if st, ok := t.(*mqtt.SubscribeToken); ok {
		if code, ok := st.Result()[filter]; ok && code == 0x80 {
			return errors.New("the broker refused this subscription")
		}
	}
	return nil
}

func (s *session) unsubscribe(filter string) error { return finish(s.client.Unsubscribe(filter)) }

// subscribed says whether topic arrives through filter, shared or not.
func subscribed(filter, topic string) bool {
	if rest, ok := strings.CutPrefix(filter, "$share/"); ok {
		_, filter, _ = strings.Cut(rest, "/")
	}
	return types.TopicMatches(filter, topic)
}

func ipOf(a net.Addr) string {
	host, _, err := net.SplitHostPort(a.String())
	if err != nil {
		return a.String()
	}
	return host
}

// everySecond runs f until ctx ends; listeners use it to drop banned addresses.
func everySecond(ctx context.Context, f func()) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			f()
		}
	}
}
