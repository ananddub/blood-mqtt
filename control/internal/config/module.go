package config

import "go.uber.org/fx"

// Path is the configuration file.
type Path string

// Module provides *Config from the file at Path.
var Module = fx.Module("config",
	fx.Provide(func(p Path) (*Config, error) { return Load(string(p)) }),
)
