package main

import (
	"os"
	"testing"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
)

func TestParseFlags(t *testing.T) {
	setFlagState(t, []string{
		"--address", "127.0.0.1:50053",
		"--metrics-address", "127.0.0.1:9302",
		"--log-level", "debug",
		"--log-method",
		"--db-batches-per-second", "7",
		"--db-host", "rethinkdb.test",
		"--db-port", "28016",
	})

	if err := parseFlags(); err != nil {
		t.Fatalf("parseFlags() error = %v", err)
	}

	opts := Options{}
	if got := opts.Address(); got != "127.0.0.1:50053" {
		t.Errorf("Address() = %q, want %q", got, "127.0.0.1:50053")
	}
	if got := opts.TelemetryAddr(); got != "127.0.0.1:9302" {
		t.Errorf("TelemetryAddr() = %q, want %q", got, "127.0.0.1:9302")
	}
	if got := opts.LogLevel(); got != "debug" {
		t.Errorf("LogLevel() = %q, want %q", got, "debug")
	}
	if !opts.LogMethod() {
		t.Error("LogMethod() = false, want true")
	}
	if got := opts.BatchesPerSecond(); got != 7 {
		t.Errorf("BatchesPerSecond() = %d, want 7", got)
	}
	if got := opts.DB().Address; got != "rethinkdb.test:28016" {
		t.Errorf("DB().Address = %q, want %q", got, "rethinkdb.test:28016")
	}
}

func TestParseFlagsUsesEnvironment(t *testing.T) {
	setFlagState(t, nil)
	t.Setenv("DB_NAME", "oos_test")
	t.Setenv("DB_USER", "testuser")
	t.Setenv("DB_PASSWORD", "test-password")

	if err := parseFlags(); err != nil {
		t.Fatalf("parseFlags() error = %v", err)
	}

	opts := Options{}
	if db := opts.DB(); db.Database != "oos_test" || db.Username != "testuser" || db.Password != "test-password" {
		t.Error("DB() did not load connection settings from the environment")
	}
}

func setFlagState(t *testing.T, args []string) {
	t.Helper()

	oldCommandLine := pflag.CommandLine
	oldArgs := os.Args
	pflag.CommandLine = pflag.NewFlagSet(name, pflag.ContinueOnError)
	os.Args = append([]string{name}, args...)
	viper.Reset()

	t.Cleanup(func() {
		pflag.CommandLine = oldCommandLine
		os.Args = oldArgs
		viper.Reset()
	})
}
