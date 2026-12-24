package main

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"google.golang.org/grpc"

	"github.com/saywich/tripgo/internal/config"
	"github.com/saywich/tripgo/internal/container"
)

func main() {
	if err := run(); err != nil {
		slog.Error("service stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.ParseEnv()
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	grpcListener, err := (&net.ListenConfig{}).Listen(ctx, "tcp", cfg.GRPCAddress)
	if err != nil {
		return err
	}
	defer grpcListener.Close()

	app, err := container.New(ctx, cfg)
	if err != nil {
		return err
	}

	app.Logger.Info("trip service started", "http_address", cfg.HTTPAddress, "grpc_address", cfg.GRPCAddress)
	defer app.Logger.Info("trip service stopped")

	errs := make(chan error, 2)
	go func() { errs <- app.Server.ListenAndServe() }()
	go func() { errs <- app.GRPC.Serve(grpcListener) }()

	var serveErr error
	select {
	case err := <-errs:
		if !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, grpc.ErrServerStopped) {
			serveErr = err
		}
	case <-ctx.Done():
	}

	stop()
	app.GRPCHealth.Shutdown()

	shutdown, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	httpErr := make(chan error, 1)
	go func() { httpErr <- shutdownServer(shutdown, app.Server) }()

	grpcErr := shutdownGRPC(shutdown, app.GRPC)
	serverErr := <-httpErr
	closeErr := app.Close(shutdown)

	return errors.Join(serveErr, serverErr, grpcErr, closeErr)
}

func shutdownServer(ctx context.Context, server *http.Server) error {
	if err := server.Shutdown(ctx); err != nil {
		return errors.Join(err, server.Close())
	}

	return nil
}

func shutdownGRPC(ctx context.Context, server *grpc.Server) error {
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.GracefulStop()
	}()

	select {
	case <-done:
		return nil
	case <-ctx.Done():
		server.Stop()
		<-done
		return ctx.Err()
	}
}
