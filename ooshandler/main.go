/*
 * Copyright 2018 National Library of Norway.
 *
 * Licensed under the Apache License, Version 2.0 (the "License");
 * you may not use this file except in compliance with the License.
 * You may obtain a copy of the License at
 *
 *       http://www.apache.org/licenses/LICENSE-2.0
 *
 * Unless required by applicable law or agreed to in writing, software
 * distributed under the License is distributed on an "AS IS" BASIS,
 * WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
 * See the License for the specific language governing permissions and
 * limitations under the License.
 */

package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	ooshandlerV1 "github.com/NationalLibraryOfNorway/veidemann/api/ooshandler/v1"
	"github.com/NationalLibraryOfNorway/veidemann/ooshandler/internal/service"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"golang.org/x/sync/errgroup"
	"google.golang.org/grpc"
)

var (
	name    = "ooshandler"
	version = ""
	commit  = ""
	date    = ""
)

func main() {
	err := run()
	if err != nil {
		slog.Error("Bye!", "error", err)
		os.Exit(1)
	}
	slog.Info("Goodbye!")
}

func run() error {
	err := parseFlags()
	if err != nil {
		return fmt.Errorf("failed to parse flags: %w", err)
	}

	opts := Options{}

	initLogger(os.Stdout, opts.LogLevel(), opts.LogMethod())

	slog.Info("Service version", "name", name, "version", version, "commit", commit, "date", date)

	batchesPerSecond := opts.BatchesPerSecond()
	if batchesPerSecond <= 0 || time.Duration(batchesPerSecond) > time.Second {
		return errors.New("db-batches-per-second must be positive and yield a nonzero interval")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	startupCtx, cancelStartup := context.WithTimeout(ctx, 10*time.Second)
	store, err := service.OpenRethinkStore(startupCtx, opts.DB())
	cancelStartup()
	if err != nil {
		return err
	}
	defer func() { _ = store.Close() }()

	oosHandler := service.NewHandler(store, time.Second/time.Duration(batchesPerSecond))
	oosService := service.NewOutOfScopeHandler(oosHandler)
	grpcServer := grpc.NewServer()
	ooshandlerV1.RegisterOosHandlerServer(grpcServer, oosService)

	addr := opts.Address()
	listener, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("failed to listen on %s: %w", addr, err)
	}

	g, groupCtx := errgroup.WithContext(ctx)
	workerCtx, cancelWorker := context.WithCancel(context.Background())
	defer cancelWorker()
	drained := make(chan struct{})
	g.Go(func() error {
		defer close(drained)
		oosHandler.Run(workerCtx)
		return nil
	})

	mux := http.NewServeMux()
	mux.Handle(opts.MetricsPath(), promhttp.Handler())
	mux.Handle(opts.ReadyPath(), http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if groupCtx.Err() != nil {
			w.WriteHeader(http.StatusServiceUnavailable)
			return
		}
		w.WriteHeader(http.StatusOK)
	}))

	telemetryServer := &http.Server{
		Addr:    opts.TelemetryAddr(),
		Handler: mux,
	}

	g.Go(func() error {
		err := telemetryServer.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	})

	slog.Info("Telemetry server listening", "address", opts.TelemetryAddr())

	g.Go(func() error { return grpcServer.Serve(listener) })

	slog.Info("gRPC server listening", "address", addr)

	<-groupCtx.Done()

	slog.Info("Shutting down gracefully")

	oosHandler.Drain()
	timer := time.AfterFunc(15*time.Second, func() {
		cancelWorker()
		grpcServer.Stop()
	})
	grpcServer.GracefulStop()
	<-drained
	timer.Stop()

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_ = telemetryServer.Shutdown(shutdownCtx)

	return g.Wait()
}

func initLogger(w io.Writer, level string, source bool) {
	levelVar := new(slog.LevelVar)
	levelVar.Set(toLogLevel(level))

	handler := slog.NewJSONHandler(w, &slog.HandlerOptions{
		AddSource: source,
		Level:     levelVar,
	})

	logger := slog.New(handler)
	slog.SetDefault(logger)

	// Redirect package-level log.Print/log.Printf/etc. to the same slog handler.
	log.SetOutput(slog.NewLogLogger(handler, slog.LevelInfo).Writer())
	log.SetFlags(0)
}

func toLogLevel(level string) slog.Level {
	switch level {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
