package main

// Protocol gateways. STOMP and CoAP clients are each given an MQTT connection to
// the broker core with their own credentials, and QUIC streams are piped into
// its TCP port, so logins, access rules, bans and kicks work as for any client.
// The core sees them all come from 127.0.0.1, so bans by IP address are
// enforced here.

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mqtt "github.com/eclipse/paho.mqtt.golang"
)

// Gateway is the configuration of one listener.
type Gateway struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen"`
	// QUIC only. Without files a self-signed certificate is made at start.
	CertFile string `json:"cert_file,omitempty"`
	KeyFile  string `json:"key_file,omitempty"`
	// Allow0RTT accepts early data, which an attacker can replay.
	Allow0RTT bool `json:"allow_0rtt,omitempty"`
}

var gatewayNames = []string{"quic", "stomp", "coap"}

// Nothing listens, and nothing beyond this machine, until someone says so.
var gatewayDefaults = map[string]Gateway{
	"quic":  {Listen: "127.0.0.1:14567"},
	"stomp": {Listen: "127.0.0.1:61613"},
	"coap":  {Listen: "127.0.0.1:5683"},
}

const maxGatewayClients = 1000

func (g Gateway) validate() error {
	host, port, err := net.SplitHostPort(g.Listen)
	n, perr := strconv.Atoi(port)
	if err != nil || perr != nil || net.ParseIP(host) == nil || n < 1 || n > 65535 {
		return errors.New("listen must be an IP address and port, such as 127.0.0.1:61613")
	}
	if (g.CertFile == "") != (g.KeyFile == "") {
		return errors.New("give both cert_file and key_file, or neither")
	}
	return nil
}

type gatewayStats struct {
	clients, in, out, refused atomic.Int64
}

// server is a running listener; Close drops its clients too.
type server interface {
	Addr() string
	Close()
}

// gatewayEnv is what a listener needs of the rest.
type gatewayEnv struct {
	// broker is the core's MQTT address.
	broker   string
	bannedIP func(ip string) bool
	stats    *gatewayStats
}

type Gateways struct {
	broker   string
	bannedIP func(string) bool

	mu      sync.Mutex
	running map[string]server
	stats   map[string]*gatewayStats
	errs    map[string]string
	notes   map[string]string
}

func newGateways(broker string, bannedIP func(string) bool) *Gateways {
	g := &Gateways{broker: broker, bannedIP: bannedIP, running: map[string]server{}, stats: map[string]*gatewayStats{}, errs: map[string]string{}, notes: map[string]string{}}
	for _, n := range gatewayNames {
		g.stats[n] = &gatewayStats{}
	}
	return g
}

func gatewayConfig(saved map[string]Gateway, name string) Gateway {
	if c, ok := saved[name]; ok {
		return c
	}
	return gatewayDefaults[name]
}

// Apply restarts the named listener as c says.
func (g *Gateways) Apply(name string, c Gateway) error {
	g.mu.Lock()
	defer g.mu.Unlock()
	if s := g.running[name]; s != nil {
		s.Close()
		delete(g.running, name)
	}
	delete(g.errs, name)
	delete(g.notes, name)
	if !c.Enabled {
		return nil
	}
	env := gatewayEnv{broker: g.broker, bannedIP: g.bannedIP, stats: g.stats[name]}
	var s server
	var note string
	var err error
	switch name {
	case "stomp":
		s, err = startSTOMP(c, env)
	case "coap":
		s, err = startCoAP(c, env)
	case "quic":
		s, note, err = startQUIC(c, env)
	}
	if err != nil {
		g.errs[name] = err.Error()
		return err
	}
	g.running[name], g.notes[name] = s, note
	log.Printf("%s gateway on %s", name, s.Addr())
	return nil
}

func (g *Gateways) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.running {
		s.Close()
	}
	clear(g.running)
}

// GatewayView is a gateway as the API shows it.
type GatewayView struct {
	Name string `json:"name"`
	Gateway
	Running   bool   `json:"running"`
	Clients   int64  `json:"clients"`
	Published int64  `json:"messages_in"`
	Delivered int64  `json:"messages_out"`
	Refused   int64  `json:"refused"`
	Error     string `json:"error,omitempty"`
	Note      string `json:"note,omitempty"`
}

func (g *Gateways) Views(saved map[string]Gateway) []GatewayView {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []GatewayView{}
	for _, n := range gatewayNames {
		s := g.stats[n]
		out = append(out, GatewayView{Name: n, Gateway: gatewayConfig(saved, n), Running: g.running[n] != nil,
			Clients: s.clients.Load(), Published: s.in.Load(), Delivered: s.out.Load(), Refused: s.refused.Load(),
			Error: g.errs[n], Note: g.notes[n]})
	}
	return out
}

func (c *Control) gatewayRoutes(handle func(string, http.HandlerFunc)) {
	handle("GET /api/gateways", func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, 200, c.gateways.Views(c.store.Get().Gateways))
	})
	handle("PUT /api/gateways/{name}", func(w http.ResponseWriter, r *http.Request) {
		name := r.PathValue("name")
		if !slices.Contains(gatewayNames, name) {
			fail(w, notFound("gateway"))
			return
		}
		in, ok := read[Gateway](w, r)
		if !ok {
			return
		}
		if err := in.validate(); err != nil {
			fail(w, err)
			return
		}
		c.gatewayMu.Lock()
		defer c.gatewayMu.Unlock()
		old := gatewayConfig(c.store.Get().Gateways, name)
		if err := c.gateways.Apply(name, in); err != nil {
			// What ran before keeps running.
			_ = c.gateways.Apply(name, old)
			writeError(w, 422, "cannot_listen", "cannot start the gateway: "+err.Error())
			return
		}
		if c.update(w, 200, func(s *State) error {
			if s.Gateways == nil {
				s.Gateways = map[string]Gateway{}
			}
			s.Gateways[name] = in
			return nil
		}, nil) {
			writeJSON(w, 200, c.gateways.Views(c.store.Get().Gateways))
		}
	})
}

// StartGateways starts what the saved state enables.
func (c *Control) StartGateways() {
	for _, n := range gatewayNames {
		if err := c.gateways.Apply(n, gatewayConfig(c.store.Get().Gateways, n)); err != nil {
			log.Printf("%s gateway: %v", n, err)
		}
	}
}

// ---- one client's MQTT connection ----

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
	if !validTopicName(topic) {
		return errors.New("invalid topic")
	}
	if err := finish(s.client.Publish(topic, qos, retain, payload)); err != nil {
		return err
	}
	s.stats.in.Add(1)
	return nil
}

func (s *session) subscribe(filter string, qos byte) error {
	if !validFilter(filter) {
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
	return topicMatches(filter, topic)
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
