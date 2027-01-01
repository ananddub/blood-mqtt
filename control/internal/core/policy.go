package core

import (
	"blood-mqtt/control/internal/rules"
)

// Policy is what the broker core enforces on its own.
type Policy struct {
	BannedClients []string        `json:"banned_clients"`
	BannedIPs     []string        `json:"banned_ips"`
	Subscribe     []rules.AutoSub `json:"subscribe"`
}
