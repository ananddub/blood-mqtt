package connectors

import (
	"context"
	"encoding/base64"
	"errors"
	"time"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

const (
	workers     = 4
	QueueDepth  = 1024 // per worker
	attempts    = 3
	sendTimeout = 5 * time.Second
)

// permanent marks an error that retrying cannot fix.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

// Connector delivers messages to one sink. Send is called concurrently.
type Connector interface {
	Send(ctx context.Context, m types.Message) error
	// Check reaches the sink for real. Only a webhook is sent anything.
	Check(ctx context.Context) error
	Close()
}

var errNotText = errors.New("the payload is not text, which this sink cannot store")

// New validates cfg and builds its client without connecting.
func New(cfg config.Bridge) (Connector, error) {
	if err := cfg.Validate(); err != nil {
		return nil, err
	}
	switch cfg.Kind {
	case "webhook":
		return newWebhook(cfg), nil
	case "kafka":
		return newKafka(cfg)
	case "rabbitmq":
		return &rabbit{cfg: cfg}, nil
	case "postgres":
		return newPostgres(cfg)
	case "redis":
		return newRedis(cfg)
	case "nats":
		return &natsSink{cfg: cfg}, nil
	case "mqtt":
		return newMQTT(cfg)
	case "mysql":
		return newMySQL(cfg)
	case "timescaledb":
		return newTimescale(cfg)
	case "mongodb":
		return newMongo(cfg)
	case "s3":
		return newS3(cfg)
	}
	h, err := newHTTPSink(cfg)
	switch {
	case err != nil:
		return nil, err
	case cfg.Kind == "clickhouse":
		return &clickhouse{h}, nil
	case cfg.Kind == "influxdb":
		return &influx{h}, nil
	default:
		return &search{h}, nil
	}
}

func joinPrefix(prefix, sep, s string) string {
	if prefix == "" {
		return s
	}
	return prefix + sep + s
}

// remaining is the time ctx has left, for clients that take a duration.
func remaining(ctx context.Context) time.Duration {
	if d, ok := ctx.Deadline(); ok {
		return max(time.Until(d), time.Millisecond)
	}
	return sendTimeout
}

// record is a message as a document store keeps it.
func record(m types.Message) map[string]any {
	doc := map[string]any{"topic": m.Topic, "qos": m.QoS, "clientid": m.ClientID, "timestamp": time.Now().UnixMilli()}
	if s, ok := m.Text(); ok {
		doc["payload"] = s
	} else {
		doc["payload"], doc["encoding"] = base64.StdEncoding.EncodeToString(m.Payload), "base64"
	}
	return doc
}
