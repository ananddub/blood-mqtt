// Package control ties the saved state to the rule engine and the broker.
package control

import (
	"context"
	"log"
	"slices"
	"strconv"
	"sync"
	"time"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

// policyOf is what the broker enforces now: live bans and auto-subscriptions.
func policyOf(bans []auth.Ban, auto []rules.AutoSub, now time.Time) core.Policy {
	p := core.Policy{BannedClients: []string{}, BannedIPs: []string{}, Subscribe: append([]rules.AutoSub{}, auto...)}
	for _, b := range bans {
		switch {
		case !b.Live(now):
		case b.By == "ip":
			p.BannedIPs = append(p.BannedIPs, b.Value)
		default:
			p.BannedClients = append(p.BannedClients, b.Value)
		}
	}
	return p
}

// Broker is what the control plane asks of the running broker.
type Broker interface {
	Publish(types.Outgoing) error
	Kick(clientID string) (bool, error)
	SetPolicy(core.Policy) error
	Username(clientID string) string
	Restart()
}

// Plane ties the saved state to the engine and the broker.
type Plane struct {
	Store   *store.Store
	Engine  *rules.Engine
	Schemas *rules.Schemas
	Auth    *auth.Authenticator
	manager *connectors.Manager
	Broker  Broker

	Monitor  *observability.Monitor
	OTel     *observability.OTel
	Gateways *gateway.Manager

	// GatewayMu orders changes of the listeners.
	GatewayMu sync.Mutex
	// policyMu keeps pushes in the order of the changes behind them.
	policyMu sync.Mutex
	// RulesMu spans a change of rules or bridges and the check between them.
	RulesMu sync.Mutex
}

// New restores the saved rules and schemas; broker may be set later.
func New(cfg *config.Config, st *store.Store, manager *connectors.Manager, broker Broker) (*Plane, error) {
	s := st.Get()
	schemas, err := rules.NewSchemas(s.Schemas)
	if err != nil {
		return nil, err
	}
	p := &Plane{Store: st, Schemas: schemas, manager: manager, Broker: broker, Auth: auth.NewAuthenticator(cfg, st.Credentials)}
	p.Monitor = observability.NewMonitor(&observability.Tracer{})
	p.OTel = observability.NewOTel(s.OTel, p.metrics)
	manager.Trace(p.OTel.Delivered)
	mqttAddr := "127.0.0.1:" + strconv.Itoa(cfg.Broker.Port)
	p.Gateways = gateway.NewManager(mqttAddr, st.IsBannedIP)
	p.Engine = rules.NewEngine(manager, schemas, func(m types.Outgoing) error { return p.Broker.Publish(m) })
	p.Engine.Permitted = func(user, id, topic string) bool { return st.AppliedACL().Publishes(user, id, topic) }
	p.Engine.Username = func(id string) string { return p.Broker.Username(id) }
	p.Engine.Banned = func(id string) bool { return st.IsBanned(id) }
	if err := p.Engine.SetRules(s.Rules); err != nil {
		return nil, err
	}
	if err := p.Engine.SetRewrites(s.Rewrites); err != nil {
		return nil, err
	}
	return p, nil
}

// Handle takes one message the broker reported: traces first, then the engine.
func (p *Plane) Handle(m types.Message) {
	p.Monitor.Tracer.Publish(m)
	m.Span = p.OTel.Sample()
	start := time.Now()
	p.Engine.Handle(m)
	p.OTel.Published(m.Span, m, start)
}

// metrics is what the OpenTelemetry exporter reports.
func (p *Plane) metrics() []observability.Metric {
	s := p.Monitor.Sample()
	var queued, inflight uint64
	for _, x := range s.Clients {
		queued, inflight = queued+x.Queued, inflight+x.Inflight
	}
	t, count, _ := p.manager.Totals()
	return []observability.Metric{
		{Name: "mqtt.connections", Value: s.Connections, Sum: false}, {Name: "mqtt.sessions", Value: s.Sessions, Sum: false}, {Name: "mqtt.retained", Value: s.Retained, Sum: false},
		{Name: "mqtt.queued", Value: queued, Sum: false}, {Name: "mqtt.inflight", Value: inflight, Sum: false},
		{Name: "mqtt.messages.received", Value: s.MessagesIn, Sum: true}, {Name: "mqtt.messages.sent", Value: s.MessagesOut, Sum: true}, {Name: "mqtt.events.dropped", Value: s.Dropped, Sum: true},
		{Name: "mqtt.bridges", Value: uint64(count), Sum: false}, {Name: "mqtt.bridge.matched", Value: t.Matched, Sum: true}, {Name: "mqtt.bridge.forwarded", Value: t.Forwarded, Sum: true},
		{Name: "mqtt.bridge.failed", Value: t.Failed, Sum: true}, {Name: "mqtt.bridge.dropped", Value: t.Dropped, Sum: true},
	}
}

// PushPolicy sends the broker the live bans and auto-subscriptions.
func (p *Plane) PushPolicy() {
	p.policyMu.Lock()
	defer p.policyMu.Unlock()
	s := p.Store.Get()
	if err := p.Broker.SetPolicy(policyOf(s.Banned, s.Auto, time.Now())); err != nil {
		log.Printf("cannot send the broker its policy: %v", err)
	}
}

// Expire drops bans that have run out, until ctx ends.
func (p *Plane) Expire(ctx context.Context) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-tick.C:
			if !slices.ContainsFunc(p.Store.Get().Banned, func(b auth.Ban) bool { return !b.Live(now) }) {
				continue
			}
			err := p.Store.Update(func(s *store.State) error {
				s.Banned = slices.DeleteFunc(s.Banned, func(b auth.Ban) bool { return !b.Live(now) })
				return nil
			})
			if err == nil {
				p.PushPolicy()
			}
		}
	}
}

// StartGateways starts what the saved state enables.
func (p *Plane) StartGateways() {
	for _, n := range gateway.Names {
		if err := p.Gateways.Apply(n, gateway.ConfigFor(p.Store.Get().Gateways, n)); err != nil {
			log.Printf("%s gateway: %v", n, err)
		}
	}
}
