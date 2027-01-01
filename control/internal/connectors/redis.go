package connectors

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"

	redis "github.com/redis/go-redis/v9"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/types"
)

type redisSink struct {
	cfg    config.Bridge
	client *redis.Client
}

// streamMax keeps a stream or list from growing without bound.
const streamMax = 100_000

func newRedis(cfg config.Bridge) (Connector, error) {
	opts, err := redis.ParseURL(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid Redis url")
	}
	opts.PoolSize = workers * 2
	opts.MaxRetries = -1 // the bridge retries
	return &redisSink{cfg, redis.NewClient(opts)}, nil
}

func (r *redisSink) Send(ctx context.Context, m types.Message) error {
	switch r.cfg.Mode {
	case "stream":
		return r.client.XAdd(ctx, &redis.XAddArgs{Stream: r.cfg.Target, MaxLen: streamMax, Approx: true,
			Values: []any{"topic", m.Topic, "payload", m.Payload, "qos", int(m.QoS)}}).Err()
	case "list":
		item := map[string]any{"topic": m.Topic}
		if s, ok := m.Text(); ok {
			item["payload"] = s
		} else {
			item["payload"], item["encoding"] = base64.StdEncoding.EncodeToString(m.Payload), "base64"
		}
		raw, err := json.Marshal(item)
		if err != nil {
			return permanent{err}
		}
		pipe := r.client.TxPipeline()
		pipe.RPush(ctx, r.cfg.Target, raw)
		pipe.LTrim(ctx, r.cfg.Target, -streamMax, -1)
		_, err = pipe.Exec(ctx)
		return err
	default:
		return r.client.Publish(ctx, joinPrefix(r.cfg.Target, ":", m.Topic), m.Payload).Err()
	}
}

func (r *redisSink) Check(ctx context.Context) error { return r.client.Ping(ctx).Err() }

func (r *redisSink) Close() { r.client.Close() }
