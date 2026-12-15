package main

import (
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/pflag"
	"github.com/spf13/viper"
	r "gopkg.in/rethinkdb/rethinkdb-go.v6"
)

const (
	readyPath   = "/readyz"
	metricsPath = "/metrics"
)

type Options struct{}

func (o Options) LogLevel() string {
	return viper.GetString("log-level")
}

func (o Options) LogMethod() bool {
	return viper.GetBool("log-method")
}

func (o Options) Address() string {
	return viper.GetString("address")
}

func (o Options) TelemetryAddr() string {
	return viper.GetString("metrics-address")
}

func (o Options) MetricsPath() string {
	return metricsPath
}

func (o Options) ReadyPath() string {
	return readyPath
}

func (o Options) BatchesPerSecond() int {
	return viper.GetInt("db-batches-per-second")
}

func (o Options) DB() r.ConnectOpts {
	return r.ConnectOpts{
		Address:    net.JoinHostPort(viper.GetString("db-host"), strconv.Itoa(viper.GetInt("db-port"))),
		Database:   viper.GetString("db-name"),
		Username:   viper.GetString("db-user"),
		Password:   viper.GetString("db-password"),
		Timeout:    5 * time.Second,
		InitialCap: 1,
		MaxOpen:    1,
		NumRetries: 1,
	}
}

func parseFlags() error {
	flags := pflag.CommandLine

	pflag.String("address", ":50052", "address and Port to bind GRPC service, in host:port format")
	pflag.String("metrics-address", ":9301", "address and Port to bind prometheus exporter, in host:port format")

	pflag.String("log-level", "info", "log level, available levels are error, warn, info and debug")
	pflag.Bool("log-method", false, "log method names")

	pflag.Int("db-batches-per-second", 2, "maximum RethinkDB batch starts per second")
	pflag.String("db-host", "localhost", "RethinkDB host")
	pflag.Int("db-port", 28015, "RethinkDB driver port")
	pflag.String("db-name", "veidemann", "RethinkDB database")
	pflag.String("db-user", "admin", "RethinkDB user")
	pflag.String("db-password", "", "RethinkDB password")
	pflag.Parse()

	viper.SetEnvKeyReplacer(strings.NewReplacer("-", "_"))
	viper.AutomaticEnv()

	return viper.BindPFlags(flags)
}
