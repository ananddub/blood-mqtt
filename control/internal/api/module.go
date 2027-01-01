package api

import (
	"context"
	"errors"
	"io/fs"
	"log"
	"net"
	"net/http"
	"strconv"
	"time"

	"go.uber.org/fx"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/observability"
)

// Module provides the *Server and serves it on the admin port.
var Module = fx.Module("api",
	fx.Provide(
		func(cfg *config.Config, m *connectors.Manager, broker *core.Supervisor, p *control.Plane, audit *observability.Audit) *Server {
			return &Server{Config: cfg, Manager: m, Core: broker, Started: time.Now(), Control: p, Audit: audit}
		},
		listen,
	),
	fx.Invoke(serve),
)

// listen claims the admin port while the application is built, so before the
// broker or anything else is started.
func listen(lc fx.Lifecycle, cfg *config.Config) (net.Listener, error) {
	host := "127.0.0.1"
	if cfg.Admin.PublicBind {
		host = "0.0.0.0"
	}
	l, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(cfg.Admin.Port)))
	if err != nil {
		return nil, err
	}
	// Serving closes it; this is for a start that fails before that.
	lc.Append(fx.StopHook(func() { _ = l.Close() }))
	return l, nil
}

func serve(lc fx.Lifecycle, stop fx.Shutdowner, cfg *config.Config, a *Server, web fs.FS, l net.Listener) {
	server := &http.Server{
		Handler:           a.Echo(web),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	lc.Append(fx.Hook{
		OnStart: func(context.Context) error {
			go func() {
				if err := server.Serve(l); !errors.Is(err, http.ErrServerClosed) {
					log.Printf("error: %v", err)
					_ = stop.Shutdown(fx.ExitCode(1))
				}
			}()
			log.Printf("MQTT broker on %s:%d, admin dashboard on http://%s", cfg.MQTTBind(), cfg.Broker.Port, l.Addr())
			return nil
		},
		OnStop: func(ctx context.Context) error {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := server.Shutdown(ctx); err != nil && !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			return nil
		},
	})
}
