package main

import (
	"context"
	"errors"
	"hash/fnv"
	"log"
	"maps"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode/utf8"
)

// BridgeConfig is one [[bridges]] entry and the body of POST /api/bridges.
type BridgeConfig struct {
	Name  string `toml:"name" json:"name"`
	Kind  string `toml:"kind" json:"kind"`
	Topic string `toml:"topic" json:"topic"`
	// URL may hold a password, so it is never returned or logged.
	URL string `toml:"url" json:"url"`
	// Target: kafka topic, postgres table, rabbitmq exchange, redis
	// channel prefix or key, nats subject prefix, mqtt topic prefix.
	Target  string            `toml:"target,omitempty" json:"target"`
	Mode    string            `toml:"mode,omitempty" json:"mode,omitempty"` // redis: publish, stream, list
	Headers map[string]string `toml:"headers,omitempty" json:"headers,omitempty"`
}

var (
	bridgeName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
	tableName  = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,62}$`)
	kafkaTopic = regexp.MustCompile(`^[A-Za-z0-9._-]{1,249}$`)
	indexName  = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]{0,254}$`)
	bucketPath = regexp.MustCompile(`^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9](/[A-Za-z0-9_-]+)*/?$`)
	headerName = regexp.MustCompile("^[A-Za-z0-9!#$%&'*+.^_`|~-]+$")
)

var urlSchemes = map[string][]string{
	"webhook":  {"http", "https"},
	"kafka":    {"kafka", "kafkas"},
	"rabbitmq": {"amqp", "amqps"},
	"postgres": {"postgres", "postgresql"},
	"redis":    {"redis", "rediss"},
	"nats":     {"nats", "tls"},
	"mqtt":     {"mqtt", "mqtts", "tcp", "ssl"},

	"mysql":         {"mysql"},
	"timescaledb":   {"postgres", "postgresql"},
	"mongodb":       {"mongodb", "mongodb+srv"},
	"clickhouse":    {"http", "https"},
	"influxdb":      {"http", "https"},
	"elasticsearch": {"http", "https"},
	"opensearch":    {"http", "https"},
	"s3":            {"http", "https"},
}

func (b BridgeConfig) validate() error {
	if !bridgeName.MatchString(b.Name) || b.Name == "." || b.Name == ".." {
		return errors.New("the name must be 1 to 64 letters, digits, '_', '-' or '.'")
	}
	schemes, ok := urlSchemes[b.Kind]
	if !ok {
		return errors.New("kind must be one of " + strings.Join(slices.Sorted(maps.Keys(urlSchemes)), ", "))
	}
	// Without a filter a bridge gets only what rules send it.
	if b.Topic != "" && !validFilter(b.Topic) {
		return errors.New("invalid topic filter")
	}
	u, err := url.Parse(b.URL)
	if err != nil || u.Host == "" || !slices.Contains(schemes, u.Scheme) {
		return errors.New("the url does not fit this kind of bridge (" + strings.Join(schemes, ", ") + ")")
	}
	switch b.Kind {
	case "postgres", "timescaledb", "mysql":
		if !tableName.MatchString(b.Target) {
			return errors.New("target must be a plain table name")
		}
	case "clickhouse":
		for _, part := range strings.SplitN(b.Target, ".", 2) {
			if !tableName.MatchString(part) {
				return errors.New("target must be a table or database.table")
			}
		}
	case "mongodb":
		if !tableName.MatchString(b.Target) {
			return errors.New("target must be a collection name")
		}
		if strings.Trim(u.Path, "/") == "" {
			return errors.New("the url must name a database: mongodb://host/database")
		}
	case "influxdb":
		if b.Target == "" || u.Query().Get("org") == "" {
			return errors.New("target must be the bucket and the url must have ?org=")
		}
	case "elasticsearch", "opensearch":
		if !indexName.MatchString(b.Target) {
			return errors.New("target must be an index name in lower case")
		}
	case "s3":
		if !bucketPath.MatchString(b.Target) {
			return errors.New("target must be bucket or bucket/prefix")
		}
		if u.User == nil {
			return errors.New("the url must hold the access key and secret: https://KEY:SECRET@host")
		}
	case "kafka":
		if !kafkaTopic.MatchString(b.Target) {
			return errors.New("target must be a Kafka topic name")
		}
	case "redis":
		switch b.Mode {
		case "", "publish":
		case "stream", "list":
			if b.Target == "" {
				return errors.New("target must be the stream or list key")
			}
		default:
			return errors.New("mode must be publish, stream or list")
		}
	case "nats", "mqtt":
		if strings.ContainsAny(b.Target, "+#*> \t\r\n\x00") {
			return errors.New("the target prefix must not hold wildcards or spaces")
		}
	}
	for k, v := range b.Headers {
		if !headerName.MatchString(k) || strings.ContainsAny(v, "\r\n\x00") {
			return errors.New("invalid header")
		}
	}
	return nil
}

func validFilter(f string) bool {
	if f == "" || len(f) > 65535 || strings.ContainsRune(f, 0) {
		return false
	}
	levels := strings.Split(f, "/")
	for i, l := range levels {
		if strings.Contains(l, "#") && (l != "#" || i != len(levels)-1) {
			return false
		}
		if strings.Contains(l, "+") && l != "+" {
			return false
		}
	}
	return true
}

// topicMatches applies MQTT filter rules; wildcards do not match $-topics.
func topicMatches(filter, topic string) bool {
	if strings.HasPrefix(topic, "$") && (strings.HasPrefix(filter, "+") || strings.HasPrefix(filter, "#")) {
		return false
	}
	f, t := strings.Split(filter, "/"), strings.Split(topic, "/")
	for i, l := range f {
		if l == "#" {
			return true
		}
		if i >= len(t) || (l != "+" && l != t[i]) {
			return false
		}
	}
	return len(f) == len(t)
}

// redactURL is scheme://host:port, without credentials, path or query.
func redactURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "hidden"
	}
	return u.Scheme + "://" + u.Host
}

// safeError is an error text with the URL and its secrets removed.
func safeError(err error, b BridgeConfig) string {
	s := strings.ReplaceAll(err.Error(), b.URL, redactURL(b.URL))
	secrets := []string{}
	if u, perr := url.Parse(b.URL); perr == nil {
		if u.User != nil {
			if p, ok := u.User.Password(); ok {
				secrets = append(secrets, p, url.QueryEscape(p))
			} else {
				secrets = append(secrets, u.User.Username()) // a bare token
			}
		}
		if len(u.Path) > 8 {
			secrets = append(secrets, u.Path, u.EscapedPath())
		}
		if u.RawQuery != "" {
			secrets = append(secrets, u.RawQuery)
		}
	}
	for _, v := range b.Headers {
		secrets = append(secrets, v)
	}
	for _, v := range secrets {
		if len(v) > 2 {
			s = strings.ReplaceAll(s, v, "***")
		}
	}
	if len(s) > 300 {
		s = strings.ToValidUTF8(s[:300], "")
	}
	return s
}

// Message is one published MQTT message.
type Message struct {
	Topic    string
	Payload  []byte
	QoS      byte
	ClientID string
	Username string
	// done, when set, is told the outcome: "" or why delivery failed.
	done func(string)
	// span is set on the few messages OpenTelemetry traces.
	span *spanRef
}

func (m Message) report(err string) {
	if m.done != nil {
		m.done(err)
	}
}

func (m Message) text() (string, bool) { return string(m.Payload), utf8.Valid(m.Payload) }

const (
	workers     = 4
	queueDepth  = 1024 // per worker
	attempts    = 3
	sendTimeout = 5 * time.Second
)

// permanent marks an error that retrying cannot fix.
type permanent struct{ error }

func (p permanent) Unwrap() error { return p.error }

type bridge struct {
	cfg    BridgeConfig
	conn   Connector
	queues [workers]chan Message
	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	spans func(ref *spanRef, name, kind, failure string, began time.Time)

	matched, forwarded, failed, dropped, unsupported atomic.Uint64
	lastError                                        atomic.Pointer[string]
}

func startBridge(cfg BridgeConfig, conn Connector) *bridge {
	return startTraced(cfg, conn, nil)
}

func startTraced(cfg BridgeConfig, conn Connector, spans func(*spanRef, string, string, string, time.Time)) *bridge {
	b := &bridge{cfg: cfg, conn: conn, spans: spans}
	b.ctx, b.cancel = context.WithCancel(context.Background())
	for i := range b.queues {
		b.queues[i] = make(chan Message, queueDepth)
		b.wg.Add(1)
		go b.run(b.queues[i])
	}
	return b
}

// enqueue never blocks. One topic always goes to one worker, which keeps
// per-topic order.
func (b *bridge) enqueue(m Message) {
	h := fnv.New32a()
	h.Write([]byte(m.Topic))
	b.matched.Add(1)
	select {
	case b.queues[h.Sum32()%workers] <- m:
	default:
		b.dropped.Add(1)
		m.report("the queue is full")
	}
}

func (b *bridge) run(q chan Message) {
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

func (b *bridge) deliver(m Message) {
	if m.span != nil && b.spans != nil {
		began, done := time.Now(), m.done
		m.done = func(failure string) {
			b.spans(m.span, b.cfg.Name, b.cfg.Kind, failure, began)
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
			m.report("")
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
	s := safeError(err, b.cfg)
	if old := b.lastError.Swap(&s); old == nil || *old != s {
		log.Printf("bridge %s: %s", b.cfg.Name, s)
	}
	// A bridge being removed or shut down has not failed the message.
	if b.ctx.Err() == nil {
		m.report(s)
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

var (
	errNameTaken = errors.New("a bridge with this name already exists")
	errNotFound  = errors.New("there is no bridge with this name")
)

// Manager owns the live bridges and keeps the configuration file in step.
type Manager struct {
	save func([]BridgeConfig) error

	mu      sync.RWMutex
	bridges []*bridge
	// Counts of deleted bridges stay in the totals.
	gone totals

	events atomic.Uint64
	// spans, set before the broker starts, records traced deliveries.
	spans func(ref *spanRef, name, kind, failure string, began time.Time)
}

type totals struct{ matched, forwarded, failed, dropped, unsupported uint64 }

func (t *totals) add(b *bridge) {
	t.matched += b.matched.Load()
	t.forwarded += b.forwarded.Load()
	t.failed += b.failed.Load()
	t.dropped += b.dropped.Load()
	t.unsupported += b.unsupported.Load()
}

// NewManager starts the configured bridges. Connections are made on first use,
// so an unreachable sink does not hold up startup.
func NewManager(cfgs []BridgeConfig, save func([]BridgeConfig) error) (*Manager, error) {
	m := &Manager{save: save}
	for _, c := range cfgs {
		conn, err := newConnector(c)
		if err != nil {
			m.Close()
			return nil, errors.New("bridge " + c.Name + ": " + safeError(err, c))
		}
		m.bridges = append(m.bridges, startBridge(c, conn))
	}
	return m, nil
}

// Trace sets the span recorder of every bridge, before any message arrives.
func (m *Manager) Trace(spans func(ref *spanRef, name, kind, failure string, began time.Time)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.spans = spans
	for _, b := range m.bridges {
		b.spans = spans
	}
}

// Publish hands a message to every matching bridge.
func (m *Manager) Publish(msg Message) {
	m.events.Add(1)
	m.mu.RLock()
	defer m.mu.RUnlock()
	for _, b := range m.bridges {
		if b.cfg.Topic != "" && topicMatches(b.cfg.Topic, msg.Topic) {
			b.enqueue(msg)
		}
	}
}

// Deliver queues a message a rule routed to the named bridge.
func (m *Manager) Deliver(name string, msg Message) error {
	m.mu.RLock()
	i := m.index(name)
	var b *bridge
	if i >= 0 {
		b = m.bridges[i]
	}
	// Released first: a full queue reports at once, and the fallback that
	// follows delivers again.
	m.mu.RUnlock()
	if b == nil {
		return errNotFound
	}
	b.enqueue(msg)
	return nil
}

func (m *Manager) configs() []BridgeConfig {
	out := make([]BridgeConfig, len(m.bridges))
	for i, b := range m.bridges {
		out[i] = b.cfg
	}
	return out
}

func (m *Manager) index(name string) int {
	return slices.IndexFunc(m.bridges, func(b *bridge) bool { return b.cfg.Name == name })
}

// Add validates, saves and starts a bridge.
func (m *Manager) Add(cfg BridgeConfig) error {
	conn, err := newConnector(cfg)
	if err != nil {
		return err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	err = nil
	if m.index(cfg.Name) >= 0 {
		err = errNameTaken
	} else if serr := m.save(append(m.configs(), cfg)); serr != nil {
		err = &saveError{serr}
	}
	if err != nil {
		conn.Close()
		return err
	}
	m.bridges = append(m.bridges, startTraced(cfg, conn, m.spans))
	return nil
}

type saveError struct{ error }

// Remove saves the list without name and stops that bridge.
func (m *Manager) Remove(name string) error {
	m.mu.Lock()
	i := m.index(name)
	if i < 0 {
		m.mu.Unlock()
		return errNotFound
	}
	b := m.bridges[i]
	if err := m.save(slices.Delete(m.configs(), i, i+1)); err != nil {
		m.mu.Unlock()
		return &saveError{err}
	}
	m.bridges = slices.Delete(m.bridges, i, i+1)
	m.mu.Unlock()
	b.stop(0)
	m.mu.Lock()
	m.gone.add(b)
	m.mu.Unlock()
	return nil
}

// BridgeView is a bridge as the API shows it.
type BridgeView struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Topic     string `json:"topic"`
	Target    string `json:"target"`
	Mode      string `json:"mode,omitempty"`
	Endpoint  string `json:"endpoint"`
	Active    bool   `json:"active"`
	Matched   uint64 `json:"matched"`
	Forwarded uint64 `json:"forwarded"`
	Failed    uint64 `json:"failed"`
	Dropped   uint64 `json:"dropped"`
	Queued    int    `json:"queued"`
	LastError string `json:"last_error,omitempty"`
	// Routes are the rules that send to this connector.
	Routes []Route `json:"routes,omitempty"`
}

// Route is one rule's use of a connector: its FROM filters.
type Route struct {
	Rule    string   `json:"rule"`
	Topics  []string `json:"topics"`
	Enabled bool     `json:"enabled"`
	// Fallback routes only carry what another connector failed to deliver.
	Fallback bool `json:"fallback,omitempty"`
}

func view(b *bridge) BridgeView {
	v := BridgeView{
		Name: b.cfg.Name, Kind: b.cfg.Kind, Topic: b.cfg.Topic, Target: b.cfg.Target, Mode: b.cfg.Mode,
		Endpoint: redactURL(b.cfg.URL), Active: true,
		Matched: b.matched.Load(), Forwarded: b.forwarded.Load(), Failed: b.failed.Load(),
		Dropped: b.dropped.Load(), Queued: b.queued(),
	}
	if e := b.lastError.Load(); e != nil {
		v.LastError = *e
	}
	return v
}

// Views lists the bridges; Totals sums them.
func (m *Manager) Views() []BridgeView {
	m.mu.RLock()
	defer m.mu.RUnlock()
	out := make([]BridgeView, len(m.bridges))
	for i, b := range m.bridges {
		out[i] = view(b)
	}
	return out
}

// View is one bridge by name.
func (m *Manager) View(name string) (BridgeView, bool) {
	for _, v := range m.Views() {
		if v.Name == name {
			return v, true
		}
	}
	return BridgeView{}, false
}

func (m *Manager) Totals() (t totals, count, active int) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	t = m.gone
	for _, b := range m.bridges {
		t.add(b)
	}
	count = len(m.bridges)
	active = count
	return
}

// Close drains and stops every bridge.
func (m *Manager) Close() {
	m.mu.Lock()
	bs := m.bridges
	m.bridges = nil
	m.mu.Unlock()
	var wg sync.WaitGroup
	for _, b := range bs {
		wg.Add(1)
		go func() { defer wg.Done(); b.stop(3 * time.Second) }()
	}
	wg.Wait()
}
