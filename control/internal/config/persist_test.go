package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"blood-mqtt/control/internal/config"
	"blood-mqtt/control/internal/testutil"
)

func TestSaveKeepsOtherSettingsAndNotTheEnvSecret(t *testing.T) {
	path := filepath.Join(t.TempDir(), "c.toml")
	os.WriteFile(path, []byte("[admin]\nport = 9000\n[jwt]\nsecret = \"\"\n[custom]\nk = 1\n"), 0o600)
	t.Setenv(config.JWTSecretEnv, testutil.Secret)
	b := config.Bridge{Name: "w", Kind: "webhook", Topic: "a/#", URL: "http://h", Headers: map[string]string{"X-A": "1"}}
	if err := config.SaveBridges(path, []config.Bridge{b}); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(path)
	if strings.Contains(string(raw), testutil.Secret) || !strings.Contains(string(raw), "[custom]") {
		t.Fatal(string(raw))
	}
	c, err := config.Load(path)
	if err != nil || c.Admin.Port != 9000 || len(c.Bridges) != 1 || c.Bridges[0].Headers["X-A"] != "1" {
		t.Fatal(c, err)
	}
	if err := config.SaveBridges(path, nil); err != nil {
		t.Fatal(err)
	}
	if c, _ = config.Load(path); len(c.Bridges) != 0 {
		t.Fatal("not removed")
	}
}
