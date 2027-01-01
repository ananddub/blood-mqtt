package connectors

import (
	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
)

// Module provides the bridges of the configuration and drains them on stop.
var Module = fx.Module("connectors",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Config, path config.Path) (*Manager, error) {
		m, err := NewManager(cfg.Bridges, func(b []config.Bridge) error { return config.SaveBridges(string(path), b) })
		if err != nil {
			return nil, err
		}
		lc.Append(fx.StopHook(m.Close))
		return m, nil
	}),
)
