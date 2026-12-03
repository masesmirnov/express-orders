package httpserver_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/httpserver"
)

const waitTimeout = 5 * time.Second

func freeAddress(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}

func start(t *testing.T, ctx context.Context, handler http.Handler, cfg httpserver.Config) <-chan error {
	t.Helper()

	runErr := make(chan error, 1)
	go func() {
		runErr <- httpserver.Run(ctx, handler, cfg, slog.New(slog.NewJSONHandler(io.Discard, nil)))
	}()
	require.Eventually(t, func() bool {
		connection, err := net.Dial("tcp", cfg.Address)
		if err != nil {
			return false
		}
		_ = connection.Close()
		return true
	}, waitTimeout, 10*time.Millisecond)
	return runErr
}

func wait[T any](t *testing.T, channel <-chan T) T {
	t.Helper()

	select {
	case value := <-channel:
		return value
	case <-time.After(waitTimeout):
		t.Fatal("nothing arrived in time")
		var zero T
		return zero
	}
}

func get(address string) <-chan *http.Response {
	responses := make(chan *http.Response, 1)
	go func() {
		response, err := http.Get("http://" + address + "/")
		if err != nil {
			responses <- nil
			return
		}
		_ = response.Body.Close()
		responses <- response
	}()
	return responses
}

func TestRun_FinishesActiveRequestsOnShutdown(t *testing.T) {
	t.Parallel()

	started, release, shutdownStarted := make(chan struct{}), make(chan struct{}), make(chan struct{})
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		w.WriteHeader(http.StatusOK)
	})
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cfg := httpserver.Config{
		Address:         freeAddress(t),
		RequestTimeout:  time.Second,
		ShutdownTimeout: waitTimeout,
		OnShutdown:      func() { close(shutdownStarted) },
	}
	runErr := start(t, ctx, handler, cfg)
	responses := get(cfg.Address)
	wait(t, started)

	cancel()
	wait(t, shutdownStarted)
	select {
	case err := <-runErr:
		t.Fatalf("Run returned before the active request completed: %v", err)
	default:
	}
	close(release)

	response := wait(t, responses)
	require.NotNil(t, response)
	assert.Equal(t, http.StatusOK, response.StatusCode)
	assert.NoError(t, wait(t, runErr))
}
