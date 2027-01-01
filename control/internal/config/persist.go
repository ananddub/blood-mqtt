package config

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"

	"github.com/BurntSushi/toml"
)

// saveBridges rewrites the [[bridges]] of the file at path, keeping every other
// setting as it is on disk (so an env-supplied secret is never written). TOML
// comments are not kept. The write is atomic and owner-only.
func SaveBridges(path string, bridges []Bridge) error {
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
