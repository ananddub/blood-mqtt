package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

const (
	jwtSecretEnv   = "BLOOD_MQTT_JWT_SECRET"
	minSecretBytes = 32
)

// Config is blood-mqtt.toml.
type Config struct {
	Admin struct {
		Port       int  `toml:"port"`
		PublicBind bool `toml:"public_bind"`
	} `toml:"admin"`
	Broker struct {
		Port       int  `toml:"port"`
		PublicBind bool `toml:"public_bind"`
	} `toml:"broker"`
	MQTT struct {
		Bind string `toml:"bind"`
	} `toml:"mqtt"`
	JWT struct {
		Secret   string `toml:"secret"`
		Issuer   string `toml:"issuer"`
		Audience string `toml:"audience"`
	} `toml:"jwt"`
	Bridges []BridgeConfig `toml:"bridges"`
}

func loadConfig(path string) (*Config, error) {
	c := &Config{}
	c.Admin.Port = 8080
	c.Broker.Port = 1883
	if _, err := toml.DecodeFile(path, c); err != nil {
		var pe toml.ParseError
		if errors.As(err, &pe) {
			// The full message quotes the file, which may hold secrets.
			return nil, fmt.Errorf("%s: invalid TOML at line %d", path, pe.Position.Line)
		}
		return nil, fmt.Errorf("cannot read the configuration file %s: %w", path, err)
	}
	if s, ok := os.LookupEnv(jwtSecretEnv); ok {
		c.JWT.Secret = s
	}
	if len(c.JWT.Secret) < minSecretBytes {
		return nil, fmt.Errorf("jwt.secret must be at least %d bytes", minSecretBytes)
	}
	for _, p := range []int{c.Admin.Port, c.Broker.Port} {
		if p < 1 || p > 65535 {
			return nil, fmt.Errorf("port %d is out of range", p)
		}
	}
	switch c.MQTT.Bind {
	case "", "0.0.0.0", "127.0.0.1":
	default:
		return nil, errors.New("mqtt.bind must be 0.0.0.0 or 127.0.0.1")
	}
	seen := map[string]bool{}
	for _, b := range c.Bridges {
		if err := b.validate(); err != nil {
			return nil, fmt.Errorf("bridge %q: %w", b.Name, err)
		}
		if seen[b.Name] {
			return nil, fmt.Errorf("bridge %q is defined twice", b.Name)
		}
		seen[b.Name] = true
	}
	return c, nil
}

// mqttBind is the address MQTT listens on: [mqtt] bind decides when it is set,
// otherwise either public_bind does.
func (c *Config) mqttBind() string {
	if c.MQTT.Bind != "" {
		return c.MQTT.Bind
	}
	if c.Admin.PublicBind || c.Broker.PublicBind {
		return "0.0.0.0"
	}
	return "127.0.0.1"
}

// saveBridges rewrites the [[bridges]] of the file at path, keeping every other
// setting as it is on disk (so an env-supplied secret is never written). TOML
// comments are not kept. The write is atomic and owner-only.
func saveBridges(path string, bridges []BridgeConfig) error {
	doc := map[string]any{}
	if _, err := toml.DecodeFile(path, &doc); err != nil {
		return errors.New("cannot reread the configuration file")
	}
	delete(doc, "bridges")
	if len(bridges) > 0 {
		doc["bridges"] = bridges
	}
	var out bytes.Buffer
	if err := toml.NewEncoder(&out).Encode(doc); err != nil {
		return err
	}
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(real), ".blood-mqtt-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(out.Bytes())
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	return os.Rename(tmp.Name(), real)
}
