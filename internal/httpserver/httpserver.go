package httpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"time"
)

const timeoutReserve = 5 * time.Second

type Config struct {
	Address         string
	RequestTimeout  time.Duration
	ShutdownTimeout time.Duration
	OnShutdown      func()
}

// Run serves handler until ctx is cancelled, then stops accepting connections
// and waits for active requests within the shutdown timeout. Requests still
// running after the timeout are interrupted and Run returns an error.
// OnShutdown, when set, is called as the shutdown starts: it must end the
// requests that would otherwise stay open for as long as the client listens.
func Run(ctx context.Context, handler http.Handler, cfg Config, logger *slog.Logger) error {
	server := &http.Server{
		Addr:              cfg.Address,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       cfg.RequestTimeout + timeoutReserve,
		WriteTimeout:      cfg.RequestTimeout + timeoutReserve,
		IdleTimeout:       60 * time.Second,
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	if cfg.OnShutdown != nil {
		server.RegisterOnShutdown(cfg.OnShutdown)
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("HTTP server started", slog.String("address", cfg.Address))
		serverErr <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErr:
		return fmt.Errorf("HTTP server: %w", err)
	case <-ctx.Done():
		logger.Info("shutdown signal received, waiting for active requests")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.ShutdownTimeout)
	defer cancel()

	if err := server.Shutdown(shutdownCtx); err != nil {
		_ = server.Close()
		return fmt.Errorf("shutdown HTTP server: %w", err)
	}
	if err := <-serverErr; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("HTTP server: %w", err)
	}
	logger.Info("HTTP server stopped, all active requests completed")
	return nil
}

// ReadyEndpoint is the address of a /ready route of an HTTP service.
type ReadyEndpoint string

// LocalReady points at the /ready route of the service listening on address
// on this host. It backs the container healthcheck.
func LocalReady(address string) (ReadyEndpoint, error) {
	_, port, err := net.SplitHostPort(address)
	if err != nil {
		return "", fmt.Errorf("parse address: %w", err)
	}
	return ReadyEndpoint("http://127.0.0.1:" + port + "/ready"), nil
}

func (e ReadyEndpoint) Ping(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, string(e), nil)
	if err != nil {
		return fmt.Errorf("build request: %w", err)
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		return fmt.Errorf("call %s: %w", e, err)
	}
	defer func() { _ = response.Body.Close() }()

	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("%s is not ready: %s", e, response.Status)
	}
	return nil
}
