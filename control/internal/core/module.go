package core

import (
	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/rules"
)

// Binary is the built-in broker, nil when none was built in.
type Binary []byte

// Override is a broker binary to run instead of the built-in one.
type Override string

// Supervisor is the broker before and after it is started. It is wired into its
// users first, and they ask it for nothing until Start has returned.
type Supervisor struct {
	*Core
	cfg      *config.Config
	override Override
	builtin  Binary
}

func NewSupervisor(cfg *config.Config, override Override, builtin Binary) *Supervisor {
	return &Supervisor{cfg: cfg, override: override, builtin: builtin}
}

// Start runs the broker; see the function Start.
func (s *Supervisor) Start(hooks Hooks) error {
	c, err := Start(s.cfg, string(s.override), s.builtin, hooks)
	s.Core = c
	return err
}

// Close stops the broker, if it was started.
func (s *Supervisor) Close() {
	if s.Core != nil {
		s.Core.Close()
	}
}

// Module provides the *Supervisor. control.Module starts it, because its hooks
// are the control plane's.
var Module = fx.Module("core",
	fx.Provide(fx.Annotate(NewSupervisor, fx.As(fx.Self()), fx.As(new(rules.Upstream)))),
)
