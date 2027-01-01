package connectors

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	pgx "github.com/jackc/pgx/v5"
	nats "github.com/nats-io/nats.go"
	amqp "github.com/rabbitmq/amqp091-go"
	redis "github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/testutil"
	"blood-mqtt/control/internal/types"
)

// Real delivery to real servers. Each sink runs only when its URL is set:
// BLOOD_MQTT_TEST_<KIND>_URL. integration.sh
// starts the servers in Docker and sets them.

func sinkURL(t *testing.T, name string) string {
	u := os.Getenv("BLOOD_MQTT_TEST_" + name + "_URL")
	if u == "" {
		t.Skip("BLOOD_MQTT_TEST_" + name + "_URL is not set")
	}
	return u
}

func testCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// deliver checks the connection, sends one message through a running bridge
// and waits for it to be counted.
func deliver(t *testing.T, cfg config.Bridge, payload string) {
	t.Helper()
	cfg.Name, cfg.Topic = "it", "it/#"
	conn, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	ctx := testCtx(t)
	for err = conn.Check(ctx); err != nil; err = conn.Check(ctx) {
		if ctx.Err() != nil {
			t.Fatal("check:", err)
		}
		time.Sleep(500 * time.Millisecond)
	}
	b := startBridge(cfg, conn)
	t.Cleanup(func() { b.stop(time.Second) })
	b.enqueue(types.Message{Topic: "it/a", Payload: []byte(payload), QoS: 1})
	testutil.Eventually(t, "delivery", func() bool { return b.forwarded.Load()+b.failed.Load() == 1 })
	if b.failed.Load() != 0 {
		t.Fatal(*b.lastError.Load())
	}
}

func want(t *testing.T, got string) {
	t.Helper()
	if got != "hello" {
		t.Fatalf("got %q", got)
	}
}

func TestKafkaSink(t *testing.T) {
	url := sinkURL(t, "KAFKA")
	topic := "bloodmqtt-it"
	addr := strings.TrimPrefix(url, "kafka://")
	admin, _ := kgo.NewClient(kgo.SeedBrokers(addr), kgo.AllowAutoTopicCreation(), kgo.DefaultProduceTopic(topic))
	defer admin.Close()
	ctx := testCtx(t)
	// Creates the topic.
	for admin.ProduceSync(ctx, &kgo.Record{Value: []byte("seed")}).FirstErr() != nil && ctx.Err() == nil {
		time.Sleep(500 * time.Millisecond)
	}
	deliver(t, config.Bridge{Kind: "kafka", URL: url, Target: topic}, "hello")
	c, _ := kgo.NewClient(kgo.SeedBrokers(addr), kgo.ConsumeTopics(topic), kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()))
	defer c.Close()
	for ctx.Err() == nil {
		var found bool
		c.PollFetches(ctx).EachRecord(func(r *kgo.Record) { found = found || (string(r.Value) == "hello" && string(r.Key) == "it/a") })
		if found {
			return
		}
	}
	t.Fatal("not consumed")
}

func TestRabbitMQSink(t *testing.T) {
	url := sinkURL(t, "RABBITMQ")
	ctx := testCtx(t)
	c, err := amqp.Dial(url)
	for err != nil && ctx.Err() == nil {
		time.Sleep(500 * time.Millisecond)
		c, err = amqp.Dial(url)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	ch, _ := c.Channel()
	q, _ := ch.QueueDeclare("", false, true, true, false, nil)
	if err := ch.QueueBind(q.Name, "it.#", "amq.topic", false, nil); err != nil {
		t.Fatal(err)
	}
	msgs, _ := ch.Consume(q.Name, "", true, true, false, false, nil)
	deliver(t, config.Bridge{Kind: "rabbitmq", URL: url}, "hello")
	select {
	case m := <-msgs:
		want(t, string(m.Body))
	case <-ctx.Done():
		t.Fatal("not consumed")
	}
}

func TestPostgresSink(t *testing.T) {
	url := sinkURL(t, "POSTGRES")
	ctx := testCtx(t)
	c, err := pgx.Connect(ctx, url)
	for err != nil && ctx.Err() == nil {
		time.Sleep(500 * time.Millisecond)
		c, err = pgx.Connect(ctx, url)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close(ctx)
	if _, err := c.Exec(ctx, "DROP TABLE IF EXISTS bloodmqtt_it; CREATE TABLE bloodmqtt_it(topic text, payload text)"); err != nil {
		t.Fatal(err)
	}
	deliver(t, config.Bridge{Kind: "postgres", URL: url, Target: "bloodmqtt_it"}, "hello")
	var got string
	if err := c.QueryRow(ctx, "SELECT payload FROM bloodmqtt_it WHERE topic='it/a'").Scan(&got); err != nil {
		t.Fatal(err)
	}
	want(t, got)
}

func TestRedisSink(t *testing.T) {
	url := sinkURL(t, "REDIS")
	ctx := testCtx(t)
	opts, _ := redis.ParseURL(url)
	c := redis.NewClient(opts)
	defer c.Close()
	for c.Ping(ctx).Err() != nil && ctx.Err() == nil {
		time.Sleep(300 * time.Millisecond)
	}
	sub := c.Subscribe(ctx, "p:it/a")
	defer sub.Close()
	if _, err := sub.Receive(ctx); err != nil {
		t.Fatal(err)
	}
	c.Del(ctx, "bloodmqtt:s", "bloodmqtt:l")
	deliver(t, config.Bridge{Kind: "redis", URL: url, Target: "p"}, "hello")
	m, err := sub.ReceiveMessage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want(t, m.Payload)
	deliver(t, config.Bridge{Kind: "redis", URL: url, Target: "bloodmqtt:s", Mode: "stream"}, "hello")
	deliver(t, config.Bridge{Kind: "redis", URL: url, Target: "bloodmqtt:l", Mode: "list"}, "hello")
	if c.XLen(ctx, "bloodmqtt:s").Val() != 1 || c.LLen(ctx, "bloodmqtt:l").Val() != 1 {
		t.Fatal("stream or list is empty")
	}
}

func TestNATSSink(t *testing.T) {
	url := sinkURL(t, "NATS")
	c, err := nats.Connect(url, nats.RetryOnFailedConnect(false))
	for i := 0; err != nil && i < 40; i++ {
		time.Sleep(300 * time.Millisecond)
		c, err = nats.Connect(url)
	}
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	sub, _ := c.SubscribeSync("p.it.a")
	c.Flush()
	deliver(t, config.Bridge{Kind: "nats", URL: url, Target: "p"}, "hello")
	m, err := sub.NextMsg(5 * time.Second)
	if err != nil {
		t.Fatal(err)
	}
	want(t, string(m.Data))
}

func TestMQTTSink(t *testing.T) {
	url := sinkURL(t, "MQTT")
	ctx := testCtx(t)
	opts := mqtt.NewClientOptions().AddBroker(strings.Replace(url, "mqtt://", "tcp://", 1)).SetClientID("bloodmqtt-it-sub")
	c := mqtt.NewClient(opts)
	for wait(ctx, c.Connect()) != nil && ctx.Err() == nil {
		time.Sleep(300 * time.Millisecond)
	}
	defer c.Disconnect(100)
	got := make(chan string, 1)
	if err := wait(ctx, c.Subscribe("p/it/a", 1, func(_ mqtt.Client, m mqtt.Message) { got <- string(m.Payload()) })); err != nil {
		t.Fatal(err)
	}
	deliver(t, config.Bridge{Kind: "mqtt", URL: url, Target: "p"}, "hello")
	select {
	case s := <-got:
		want(t, s)
	case <-ctx.Done():
		t.Fatal("not received")
	}
}
