package connectors

import (
	"blood-mqtt/control/internal/redact"
)

// BridgeView is a bridge as the API shows it.
type BridgeView struct {
	Name      string `json:"name"`
	Kind      string `json:"kind"`
	Topic     string `json:"topic"`
	Target    string `json:"target"`
	Mode      string `json:"mode,omitempty"`
	Endpoint  string `json:"endpoint"`
	Active    bool   `json:"active"`
	Matched   uint64 `json:"matched"`
	Forwarded uint64 `json:"forwarded"`
	Failed    uint64 `json:"failed"`
	Dropped   uint64 `json:"dropped"`
	Queued    int    `json:"queued"`
	LastError string `json:"last_error,omitempty"`
	// Routes are the rules that send to this connector.
	Routes []Route `json:"routes,omitempty"`
}

// Route is one rule's use of a connector: its FROM filters.
type Route struct {
	Rule    string   `json:"rule"`
	Topics  []string `json:"topics"`
	Enabled bool     `json:"enabled"`
	// Fallback routes only carry what another connector failed to deliver.
	Fallback bool `json:"fallback,omitempty"`
}

func viewOf(b *bridge) BridgeView {
	v := BridgeView{
		Name: b.cfg.Name, Kind: b.cfg.Kind, Topic: b.cfg.Topic, Target: b.cfg.Target, Mode: b.cfg.Mode,
		Endpoint: redact.URL(b.cfg.URL), Active: true,
		Matched: b.matched.Load(), Forwarded: b.forwarded.Load(), Failed: b.failed.Load(),
		Dropped: b.dropped.Load(), Queued: b.queued(),
	}
	if e := b.lastError.Load(); e != nil {
		v.LastError = *e
	}
	return v
}
