package store

import (
	"strings"

	"go.uber.org/fx"

	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/rules"
)

// Module provides the *Store beside the configuration file, also as the views
// of it that other modules ask for.
var Module = fx.Module("store",
	fx.Provide(fx.Annotate(
		func(p config.Path) (*Store, error) {
			return Open(strings.TrimSuffix(string(p), ".toml") + ".state.json")
		},
		fx.As(fx.Self()),
		fx.As(new(rules.Saved)),
		fx.As(new(auth.CredentialSource)),
		fx.As(new(gateway.BanList)),
		fx.As(new(observability.Saved)),
	)),
)
