package cli

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain points the whole package at a config file of its own.
//
// The tests did not pass --config, so they read ~/.omniharness.toml: the
// developer's real setup, with its own model choice and MCP server list. A
// test run therefore started whatever servers that file named and asserted
// against whatever model that file happened to select. CI has no such file,
// which is why this only ever misbehaved on a machine someone actually uses.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "omniharness-cli-test")
	if err != nil {
		panic(err)
	}
	if err := os.Setenv("OMNIHARNESS_CONFIG", filepath.Join(dir, "config.toml")); err != nil {
		panic(err)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}
