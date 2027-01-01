package core

import (
	"path/filepath"
	"testing"

	"github.com/BurntSushi/toml"

	"blood-mqtt/control/internal/config"
)

// The core's file says whether to use io_uring, as blood-mqtt.toml does.
func TestConfigurePassesIOUring(t *testing.T) {
	for _, on := range []bool{false, true} {
		cfg := &config.Config{}
		cfg.Broker.IOUring = on
		c := &Core{cfg: cfg, confPath: filepath.Join(t.TempDir(), "core.toml")}
		if err := c.configure(); err != nil {
			t.Fatal(err)
		}
		written := &config.Config{}
		if _, err := toml.DecodeFile(c.confPath, written); err != nil {
			t.Fatal(err)
		}
		if written.Broker.IOUring != on {
			t.Fatalf("io_uring = %v, want %v", written.Broker.IOUring, on)
		}
	}
}
