package gateway

import (
	"strconv"

	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
)

// BanList says which addresses are banned.
type BanList interface {
	IsBannedIP(ip string) bool
}

// Local makes the manager of listeners in front of the broker on this machine.
func Local(cfg *config.Config, bans BanList) *Manager {
	return NewManager("127.0.0.1:"+strconv.Itoa(cfg.Broker.Port), bans.IsBannedIP)
}

// Module provides the gateway *Manager. control.Module starts and closes the
// listeners, because they must follow the broker.
var Module = fx.Module("gateway", fx.Provide(Local))
