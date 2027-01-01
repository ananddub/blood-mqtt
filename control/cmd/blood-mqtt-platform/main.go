// Blood MQTT Platform, Go control plane. It runs the Blood broker as a
// child process and serves the bridges, the admin API and the dashboard.
//
//	blood_mqtt_platform [-core path] [config.toml]
package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"blood-mqtt/control/internal/api"
	"blood-mqtt/control/internal/assets"
	"blood-mqtt/control/internal/auth"
	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/connectors"
	"blood-mqtt/control/internal/control"
	"blood-mqtt/control/internal/core"
	"blood-mqtt/control/internal/observability"
	"blood-mqtt/control/internal/store"
	"blood-mqtt/control/internal/types"
)

func run() error {
	override := flag.String("core", "", "broker core binary to run instead of the built-in one")
	flag.Parse()
	path := "blood-mqtt.toml"
	if flag.NArg() > 0 {
		path = flag.Arg(0)
	}
	cfg, err := config.Load(path)
	if err != nil {
		return err
	}
	web, err := assets.Web()
	if err != nil {
		return err
	}
	manager, err := connectors.NewManager(cfg.Bridges, func(b []config.Bridge) error { return config.SaveBridges(path, b) })
	if err != nil {
		return err
	}
	defer manager.Close()

	host := "127.0.0.1"
	if cfg.Admin.PublicBind {
		host = "0.0.0.0"
	}
	// Both ports are claimed before anything is served.
	listener, err := net.Listen("tcp4", net.JoinHostPort(host, strconv.Itoa(cfg.Admin.Port)))
	if err != nil {
		return err
	}
	defer listener.Close()
	state, err := store.Open(strings.TrimSuffix(path, ".toml") + ".state.json")
	if err != nil {
		return err
	}
	plane, err := control.New(cfg, state, manager, nil)
	if err != nil {
		return err
	}
	defer plane.Auth.Close()
	defer plane.Engine.StopWindows()
	// The feed is held until the control plane can reach the broker.
	ready := make(chan struct{})
	broker, err := core.Start(cfg, *override, assets.Core(), core.Hooks{
		Publish:  func(m types.Message) { <-ready; plane.Handle(m) },
		Auth:     plane.Auth.Handler,
		ACL:      state.AppliedACL,
		Attached: func(*core.Core) { <-ready; plane.PushPolicy() },
	})
	if err != nil {
		return err
	}
	defer broker.Close()
	plane.Broker = broker
	close(ready)
	plane.PushPolicy()

	audit, err := observability.OpenAudit(strings.TrimSuffix(path, ".toml") + ".audit.jsonl")
	if err != nil {
		return err
	}
	a := &api.Server{Config: cfg, Manager: manager, Core: broker, Started: time.Now(), Control: plane, Audit: audit}
	server := &http.Server{
		Handler:           a.Handler(web),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go plane.Expire(ctx)
	go plane.OTel.Run(ctx)
	go plane.Monitor.Run(ctx, func(ctx context.Context) ([]byte, error) {
		status, body, err := broker.Get(ctx, "/api/stats", "Bearer "+auth.AdminToken(cfg, time.Now()))
		if err == nil && status != http.StatusOK {
			err = errors.New("no stats")
		}
		return body, err
	})
	plane.StartGateways()
	defer plane.Gateways.Close()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	log.Printf("MQTT broker on %s:%d, admin dashboard on http://%s:%d", cfg.MQTTBind(), cfg.Broker.Port, host, cfg.Admin.Port)
	select {
	case err := <-served:
		return err
	case <-ctx.Done():
	}
	shutdown, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := server.Shutdown(shutdown); err != nil && !errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return nil
}

func main() {
	if err := run(); err != nil {
		log.Fatalf("error: %v", err)
	}
}
