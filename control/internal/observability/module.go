package observability

import (
	"strings"

	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
)

// Saved is the saved exporter configuration.
type Saved interface{ SavedOTel() OTelConfig }

// MetricsSource reads the numbers the exporter reports.
type MetricsSource func() []Metric

// Module provides the tracer, slow subscriber monitor, OTLP exporter and audit
// log. control.Module runs the monitor and the exporter.
var Module = fx.Module("observability",
	fx.Provide(
		func() *Monitor { return NewMonitor(&Tracer{}) },
		func(saved Saved, metrics MetricsSource) *OTel { return NewOTel(saved.SavedOTel(), metrics) },
		func(p config.Path) (*Audit, error) {
			return OpenAudit(strings.TrimSuffix(string(p), ".toml") + ".audit.jsonl")
		},
	),
)
