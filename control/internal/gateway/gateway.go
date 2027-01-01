// Package gateway serves the QUIC, STOMP and CoAP listeners.
package gateway

import (
	"errors"
	"log"
	"net"
	"strconv"
	"sync"
	"sync/atomic"
)

// Protocol gateways. STOMP and CoAP clients are each given an MQTT connection to
// the broker core with their own credentials, and QUIC streams are piped into
// its TCP port, so logins, access rules, bans and kicks work as for any client.
// The core sees them all come from 127.0.0.1, so bans by IP address are
// enforced here.

// Config is the configuration of one listener.
type Config struct {
	Enabled bool   `json:"enabled"`
	Listen  string `json:"listen" validate:"required"`
	// QUIC only. Without files a self-signed certificate is made at start.
	CertFile string `json:"cert_file,omitempty" validate:"required_with=KeyFile"`
	KeyFile  string `json:"key_file,omitempty" validate:"required_with=CertFile"`
	// Allow0RTT accepts early data, which an attacker can replay.
	Allow0RTT bool `json:"allow_0rtt,omitempty"`
}

var Names = []string{"quic", "stomp", "coap"}

// Nothing listens, and nothing beyond this machine, until someone says so.
var gatewayDefaults = map[string]Config{
	"quic":  {Listen: "127.0.0.1:14567"},
	"stomp": {Listen: "127.0.0.1:61613"},
	"coap":  {Listen: "127.0.0.1:5683"},
}

const maxGatewayClients = 1000

func (g Config) Validate() error {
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

type Manager struct {
	broker   string
	bannedIP func(string) bool

	mu      sync.Mutex
	running map[string]server
	stats   map[string]*gatewayStats
	errs    map[string]string
	notes   map[string]string
}

func NewManager(broker string, bannedIP func(string) bool) *Manager {
	g := &Manager{broker: broker, bannedIP: bannedIP, running: map[string]server{}, stats: map[string]*gatewayStats{}, errs: map[string]string{}, notes: map[string]string{}}
	for _, n := range Names {
		g.stats[n] = &gatewayStats{}
	}
	return g
}

func ConfigFor(saved map[string]Config, name string) Config {
	if c, ok := saved[name]; ok {
		return c
	}
	return gatewayDefaults[name]
}

// Apply restarts the named listener as c says.
func (g *Manager) Apply(name string, c Config) error {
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

func (g *Manager) Close() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, s := range g.running {
		s.Close()
	}
	clear(g.running)
}

// View is a gateway as the API shows it.
type View struct {
	Name string `json:"name"`
	Config
	Running   bool   `json:"running"`
	Clients   int64  `json:"clients"`
	Published int64  `json:"messages_in"`
	Delivered int64  `json:"messages_out"`
	Refused   int64  `json:"refused"`
	Error     string `json:"error,omitempty"`
	Note      string `json:"note,omitempty"`
}

func (g *Manager) Views(saved map[string]Config) []View {
	g.mu.Lock()
	defer g.mu.Unlock()
	out := []View{}
	for _, n := range Names {
		s := g.stats[n]
		out = append(out, View{Name: n, Config: ConfigFor(saved, n), Running: g.running[n] != nil,
			Clients: s.clients.Load(), Published: s.in.Load(), Delivered: s.out.Load(), Refused: s.refused.Load(),
			Error: g.errs[n], Note: g.notes[n]})
	}
	return out
}
