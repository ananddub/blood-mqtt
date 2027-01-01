package control

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"go.uber.org/fx"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/types"
)

// Module provides the *Plane and runs the broker, the background workers and
// the gateways.
var Module = fx.Module("control",
	fx.Provide(
		metrics,
		func(x parts, broker *core.Supervisor) *Plane {
			p := &Plane{Broker: broker}
			p.assemble(x)
			return p
		},
	),
	fx.Invoke(run),
)

// run starts the broker first and stops it after what depends on it.
func run(lc fx.Lifecycle, cfg *config.Config, p *Plane, broker *core.Supervisor) {
	ctx, cancel := context.WithCancel(context.Background())
	var workers sync.WaitGroup
	stats := func(ctx context.Context) ([]byte, error) {
		status, body, err := broker.Get(ctx, "/api/stats", "Bearer "+auth.AdminToken(cfg, time.Now()))
		if err == nil && status != http.StatusOK {
			err = errors.New("no stats")
		}
		return body, err
	}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			// The feed is held until the control plane can reach the broker.
			ready := make(chan struct{})
			err := broker.Start(core.Hooks{
				Publish:  func(m types.Message) { <-ready; p.Handle(m) },
				Auth:     p.Auth.Handler,
				ACL:      p.Store.AppliedACL,
				Attached: func(*core.Core) { <-ready; p.PushPolicy() },
			})
			if err != nil {
				return err
			}
			close(ready)
			p.PushPolicy()
			workers.Go(func() { p.Expire(ctx) })
			workers.Go(func() { p.OTel.Run(ctx) })
			workers.Go(func() { p.Monitor.Run(ctx, stats) })
			p.StartGateways()
			return nil
		},
		OnStop: func(context.Context) error {
			cancel()
			workers.Wait()
			p.Gateways.Close()
			broker.Close()
			return nil
		},
	})
}
