package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/tls"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/nats-io/nats.go"
	amqp "github.com/rabbitmq/amqp091-go"
	"github.com/redis/go-redis/v9"
	"github.com/twmb/franz-go/pkg/kgo"
	"github.com/twmb/franz-go/pkg/sasl/plain"
)

// Connector delivers messages to one sink. Send is called concurrently.
type Connector interface {
	Send(ctx context.Context, m Message) error
	// Check reaches the sink for real. Only a webhook is sent anything.
	Check(ctx context.Context) error
	Close()
}

var errNotText = errors.New("the payload is not text, which this sink cannot store")

// newConnector validates cfg and builds its client without connecting.
func newConnector(cfg BridgeConfig) (Connector, error) {
	if err := cfg.validate(); err != nil {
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

// ---- webhook ----

type webhook struct {
	cfg    BridgeConfig
	client *http.Client
}

func newWebhook(cfg BridgeConfig) *webhook {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.MaxIdleConnsPerHost = workers * 2
	return &webhook{cfg, &http.Client{
		Transport: t,
		// A redirect would turn the POST into a GET, or leak the headers.
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}}
}

func (w *webhook) post(ctx context.Context, m Message, test bool) error {
	body := map[string]any{"bridge": w.cfg.Name, "topic": m.Topic}
	if s, ok := m.text(); ok {
		body["payload"] = s
	} else {
		body["payload"], body["encoding"] = base64.StdEncoding.EncodeToString(m.Payload), "base64"
	}
	raw, err := json.Marshal(body)
	if err != nil {
		return permanent{err}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, w.cfg.URL, bytes.NewReader(raw))
	if err != nil {
		return permanent{err}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "blood-mqtt")
	for k, v := range w.cfg.Headers {
		if strings.EqualFold(k, "Host") {
			req.Host = v
		} else {
			req.Header.Set(k, v)
		}
	}
	if test {
		req.Header.Set("X-Blood-MQTT-Test", "true")
	}
	res, err := w.client.Do(req)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode/100 != 2 {
		err := fmt.Errorf("the endpoint answered %d", res.StatusCode)
		if res.StatusCode < 500 && res.StatusCode != 408 && res.StatusCode != 429 {
			return permanent{err}
		}
		return err
	}
	return nil
}

func (w *webhook) Send(ctx context.Context, m Message) error { return w.post(ctx, m, false) }
func (w *webhook) Check(ctx context.Context) error {
	return w.post(ctx, Message{Topic: "blood-mqtt/test", Payload: []byte("test")}, true)
}
func (w *webhook) Close() { w.client.CloseIdleConnections() }

// ---- kafka ----

type kafka struct {
	cfg    BridgeConfig
	client *kgo.Client
}

func newKafka(cfg BridgeConfig) (Connector, error) {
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

func (k *kafka) Send(ctx context.Context, m Message) error {
	return k.client.ProduceSync(ctx, &kgo.Record{
		Key:     []byte(m.Topic),
		Value:   m.Payload,
		Headers: []kgo.RecordHeader{{Key: "mqtt_topic", Value: []byte(m.Topic)}, {Key: "mqtt_qos", Value: []byte(strconv.Itoa(int(m.QoS)))}},
	}).FirstErr()
}

func (k *kafka) Check(ctx context.Context) error { return k.client.Ping(ctx) }
func (k *kafka) Close()                          { k.client.Close() }

// ---- rabbitmq ----

// rabbit publishes with confirms to an exchange (default amq.topic), the
// routing key being the MQTT topic with '.' for '/'. A small pool of channels
// shares one connection, redialled when it drops.
type rabbit struct {
	cfg BridgeConfig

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

func (r *rabbit) Send(ctx context.Context, m Message) error {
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

// ---- postgres ----

type postgres struct {
	columns string
	pool    *pgxpool.Pool
	table   string
	insert  string
}

func newPostgres(cfg BridgeConfig) (Connector, error) {
	pc, err := pgxpool.ParseConfig(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid PostgreSQL url")
	}
	pc.MaxConns = workers
	pc.ConnConfig.ConnectTimeout = sendTimeout
	pool, err := pgxpool.NewWithConfig(context.Background(), pc)
	if err != nil {
		return nil, err
	}
	// The table name was checked to be a plain identifier; quoting it would
	// change how its case is read.
	return &postgres{"topic, payload", pool, cfg.Target, "INSERT INTO " + cfg.Target + " (topic, payload) VALUES ($1, $2)"}, nil
}

// newTimescale is the PostgreSQL sink writing (time, topic, payload) rows.
func newTimescale(cfg BridgeConfig) (Connector, error) {
	c, err := newPostgres(cfg)
	if err != nil {
		return nil, err
	}
	p := c.(*postgres)
	p.columns = "time, topic, payload"
	p.insert = "INSERT INTO " + cfg.Target + " (time, topic, payload) VALUES (now(), $1, $2)"
	return p, nil
}

func (p *postgres) Send(ctx context.Context, m Message) error {
	s, ok := m.text()
	if !ok || strings.ContainsRune(s, 0) {
		return permanent{errNotText}
	}
	_, err := p.pool.Exec(ctx, p.insert, m.Topic, s)
	var pe *pgconn.PgError
	// Syntax, missing table, constraint and data errors will not heal.
	if errors.As(err, &pe) && (strings.HasPrefix(pe.Code, "42") || strings.HasPrefix(pe.Code, "23") || strings.HasPrefix(pe.Code, "22")) {
		return permanent{err}
	}
	return err
}

// Check connects and reads no rows of the two columns an insert needs.
func (p *postgres) Check(ctx context.Context) error {
	rows, err := p.pool.Query(ctx, "SELECT "+p.columns+" FROM "+p.table+" LIMIT 0", pgx.QueryExecModeSimpleProtocol)
	if err != nil {
		return err
	}
	rows.Close()
	return rows.Err()
}

func (p *postgres) Close() { p.pool.Close() }

// ---- redis ----

type redisSink struct {
	cfg    BridgeConfig
	client *redis.Client
}

// streamMax keeps a stream or list from growing without bound.
const streamMax = 100_000

func newRedis(cfg BridgeConfig) (Connector, error) {
	opts, err := redis.ParseURL(cfg.URL)
	if err != nil {
		return nil, errors.New("invalid Redis url")
	}
	opts.PoolSize = workers * 2
	opts.MaxRetries = -1 // the bridge retries
	return &redisSink{cfg, redis.NewClient(opts)}, nil
}

func (r *redisSink) Send(ctx context.Context, m Message) error {
	switch r.cfg.Mode {
	case "stream":
		return r.client.XAdd(ctx, &redis.XAddArgs{Stream: r.cfg.Target, MaxLen: streamMax, Approx: true,
			Values: []any{"topic", m.Topic, "payload", m.Payload, "qos", int(m.QoS)}}).Err()
	case "list":
		item := map[string]any{"topic": m.Topic}
		if s, ok := m.text(); ok {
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
func (r *redisSink) Close()                          { r.client.Close() }

// ---- nats ----

// natsSink publishes core NATS to prefix.a.b for topic a/b, over one shared,
// self-reconnecting connection.
type natsSink struct {
	cfg BridgeConfig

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
func (n *natsSink) Send(ctx context.Context, m Message) error {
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

// ---- mqtt ----

type mqttSink struct {
	cfg  BridgeConfig
	opts *mqtt.ClientOptions

	mu     sync.Mutex
	client mqtt.Client
	closed bool
}

func newMQTT(cfg BridgeConfig) (Connector, error) {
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

func (s *mqttSink) Send(ctx context.Context, m Message) error {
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
