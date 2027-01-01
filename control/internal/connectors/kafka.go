package connectors

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/url"
	"strconv"
	"strings"

	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type kafka struct {
	cfg    config.Bridge
	client *kgo.Client
}

func newKafka(cfg config.Bridge) (Connector, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid url")
	}
	var brokers []string
	for _, h := range strings.Split(u.Host, ",") {
		if _, _, err := net.SplitHostPort(h); err != nil {
			h = net.JoinHostPort(h, "9092")
		}
		brokers = append(brokers, h)
	}
	opts := []kgo.Opt{
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(cfg.Target),
		kgo.RecordDeliveryTimeout(sendTimeout),
		kgo.ProduceRequestTimeout(sendTimeout),
		kgo.ProducerLinger(0),
	}
	if u.Scheme == "kafkas" {
		opts = append(opts, kgo.DialTLSConfig(&tls.Config{MinVersion: tls.VersionTLS12}))
	}
	if u.User != nil {
		pass, _ := u.User.Password()
		opts = append(opts, kgo.SASL(plain.Auth{User: u.User.Username(), Pass: pass}.AsMechanism()))
	}
	c, err := kgo.NewClient(opts...)
	if err != nil {
		return nil, err
	}
	return &kafka{cfg, c}, nil
}

func (k *kafka) Send(ctx context.Context, m types.Message) error {
	return k.client.ProduceSync(ctx, &kgo.Record{
		Key:     []byte(m.Topic),
		Value:   m.Payload,
		Headers: []kgo.RecordHeader{{Key: "mqtt_topic", Value: []byte(m.Topic)}, {Key: "mqtt_qos", Value: []byte(strconv.Itoa(int(m.QoS)))}},
	}).FirstErr()
}

func (k *kafka) Check(ctx context.Context) error { return k.client.Ping(ctx) }

func (k *kafka) Close() { k.client.Close() }
