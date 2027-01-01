package rules

import (
	"go.uber.org/fx"

	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/types"
)

// Saved is the saved state the engine starts from and consults.
type Saved interface {
	SavedSchemas() []Schema
	SavedRules() []Rule
	SavedRewrites() []Rewrite
	// Publishes says whether the access rules let a client publish.
	Publishes(username, clientID, topic string) bool
	IsBanned(clientID string) bool
}

// Upstream is what the engine asks of the broker.
type Upstream interface {
	Publish(types.Outgoing) error
	Username(clientID string) string
}

// Restore builds the engine with the saved rules and rewrites.
func Restore(bridges bridgeSink, schemas *Schemas, broker Upstream, saved Saved) (*Engine, error) {
	// broker may not be running yet, so it is only asked per message.
	e := NewEngine(bridges, schemas, func(m types.Outgoing) error { return broker.Publish(m) })
	e.Permitted = saved.Publishes
	e.Username = func(id string) string { return broker.Username(id) }
	e.Banned = saved.IsBanned
	if err := e.SetRules(saved.SavedRules()); err != nil {
		return nil, err
	}
	if err := e.SetRewrites(saved.SavedRewrites()); err != nil {
		return nil, err
	}
	return e, nil
}

// Module provides the schema registry and the engine, and stops its timers.
var Module = fx.Module("rules",
	fx.Provide(
		func(saved Saved) (*Schemas, error) { return NewSchemas(saved.SavedSchemas()) },
		func(lc fx.Lifecycle, bridges *connectors.Manager, schemas *Schemas, broker Upstream, saved Saved) (*Engine, error) {
			e, err := Restore(bridges, schemas, broker, saved)
			if err != nil {
				return nil, err
			}
			lc.Append(fx.StopHook(func() {
				e.StopWindows()
				e.Delayed.Clear()
			}))
			return e, nil
		},
	),
)
