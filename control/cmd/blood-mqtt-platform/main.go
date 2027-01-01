// Blood MQTT Platform, Go control plane. It runs the Blood broker as a
// child process and serves the bridges, the admin API and the dashboard.
//
//	blood_mqtt_platform [-core path] [config.toml]
package main

import (
	"context"
	"flag"
	"log"
	"os"
	"time"

	"go.uber.org/dig"
	"go.uber.org/fx"

	"blood-mqtt/control/internal/api"
	"blood-mqtt/control/internal/assets"
	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/gateway"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/rules"
	"blood-mqtt/control/internal/store"
)

// options is the whole application. The order of control and api matters: the
// broker starts before the dashboard is served and stops after it.
func options(path config.Path, override core.Override) fx.Option {
	return fx.Options(
		fx.Supply(path, override),
		config.Module,
		assets.Module,
		store.Module,
		connectors.Module,
		auth.Module,
		core.Module,
		rules.Module,
		gateway.Module,
		observability.Module,
		control.Module,
		api.Module,
		fx.StartTimeout(30*time.Second),
		fx.StopTimeout(20*time.Second),
		fx.NopLogger,
	)
}

func run() (int, error) {
	override := flag.String("core", "", "broker core binary to run instead of the built-in one")
	flag.Parse()
	path := "blood-mqtt.toml"
	if flag.NArg() > 0 {
		path = flag.Arg(0)
	}
	app := fx.New(options(config.Path(path), core.Override(*override)))
	if err := app.Err(); err != nil {
		return 1, dig.RootCause(err)
	}
	start, cancel := context.WithTimeout(context.Background(), app.StartTimeout())
	defer cancel()
	if err := app.Start(start); err != nil {
		return 1, err
	}
	signal := <-app.Wait()
	stop, cancelStop := context.WithTimeout(context.Background(), app.StopTimeout())
	defer cancelStop()
	if err := app.Stop(stop); err != nil {
		return 1, err
	}
	return signal.ExitCode, nil
}

func main() {
	code, err := run()
	if err != nil {
		log.Printf("error: %v", err)
	}
	os.Exit(code)
}
