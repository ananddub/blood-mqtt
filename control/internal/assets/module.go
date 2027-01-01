package assets

import (
	"go.uber.org/fx"

	"blood-mqtt/control/internal/core"
)

// Module provides the built dashboard and the built-in broker.
var Module = fx.Module("assets",
	fx.Provide(Web, func() core.Binary { return Core() }),
)
