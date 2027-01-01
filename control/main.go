// Blood MQTT Platform, Go control plane. It runs the Blood broker as a
// child process and serves the bridges, the admin API and the dashboard.
//
//	blood_mqtt_platform [-core path] [config.toml]
package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"io/fs"
	"log"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// assets holds the broker core and the built dashboard; build.sh fills it.
//
//go:embed all:assets
var assets embed.FS

func run() error {
	override := flag.String("core", "", "broker core binary to run instead of the built-in one")
	flag.Parse()
	path := "blood-mqtt.toml"
	if flag.NArg() > 0 {
		path = flag.Arg(0)
	}
	cfg, err := loadConfig(path)
	if err != nil {
		return err
	}
	web, err := fs.Sub(assets, "assets/web")
	if err != nil {
		return err
	}
	manager, err := NewManager(cfg.Bridges, func(b []BridgeConfig) error { return saveBridges(path, b) })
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
	store, err := openStore(strings.TrimSuffix(path, ".toml") + ".state.json")
	if err != nil {
		return err
	}
	control, err := newControl(cfg, store, manager, nil)
	if err != nil {
		return err
	}
	defer control.auth.Close()
	defer control.engine.StopWindows()
	// The feed is held until the control plane can reach the broker.
	ready := make(chan struct{})
	core, err := StartCore(cfg, *override, Hooks{
		Publish:  func(m Message) { <-ready; control.Handle(m) },
		Auth:     control.auth.handler,
		ACL:      store.applied,
		Attached: func(*Core) { <-ready; control.PushPolicy() },
	})
	if err != nil {
		return err
	}
	defer core.Close()
	control.broker = core
	close(ready)
	control.PushPolicy()

	audit, err := openAudit(strings.TrimSuffix(path, ".toml") + ".audit.jsonl")
	if err != nil {
		return err
	}
	a := &api{cfg: cfg, manager: manager, core: core, started: time.Now(), control: control, audit: audit}
	server := &http.Server{
		Handler:           a.handler(web),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		IdleTimeout:       time.Minute,
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go control.Expire(ctx)
	go control.otel.Run(ctx)
	go control.monitor.Run(ctx, func(ctx context.Context) ([]byte, error) {
		status, body, err := core.Get(ctx, "/api/stats", "Bearer "+adminToken(cfg, time.Now()))
		if err == nil && status != http.StatusOK {
			err = errors.New("no stats")
		}
		return body, err
	})
	control.StartGateways()
	defer control.gateways.Close()
	served := make(chan error, 1)
	go func() { served <- server.Serve(listener) }()
	log.Printf("MQTT broker on %s:%d, admin dashboard on http://%s:%d", cfg.mqttBind(), cfg.Broker.Port, host, cfg.Admin.Port)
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
