package auth

import (
	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
)

// CredentialSource is what a login is checked against.
type CredentialSource interface {
	Credentials() ([]Backend, []User)
}

// Module provides the *Authenticator and closes its database connections.
var Module = fx.Module("auth",
	fx.Provide(func(lc fx.Lifecycle, cfg *config.Config, src CredentialSource) *Authenticator {
		a := NewAuthenticator(cfg, src.Credentials)
		lc.Append(fx.StopHook(a.Close))
		return a
	}),
)
