package main

import (
	"testing"

	"go.uber.org/fx"
)

// Every dependency of the application has a provider, and there is no cycle.
func TestWiring(t *testing.T) {
	if err := fx.ValidateApp(options("blood-mqtt.toml", "")); err != nil {
		t.Fatal(err)
	}
}
