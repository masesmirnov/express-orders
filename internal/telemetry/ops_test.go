package telemetry_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/telemetry"
)

func freeAddress(t *testing.T) string {
	t.Helper()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	address := listener.Addr().String()
	require.NoError(t, listener.Close())
	return address
}

func get(t *testing.T, url string) (int, string) {
	t.Helper()

	var response *http.Response
	require.Eventually(t, func() bool {
		var err error
		response, err = http.Get(url)
		return err == nil
	}, time.Second, 5*time.Millisecond)
	defer func() { _ = response.Body.Close() }()

	body, err := io.ReadAll(response.Body)
	require.NoError(t, err)
	return response.StatusCode, string(body)
}

func TestStartOps(t *testing.T) {
	t.Parallel()

	registry := telemetry.NewRegistry()
	served := prometheus.NewCounter(prometheus.CounterOpts{Name: "orders_served_total", Help: "Orders served."})
	registry.MustRegister(served)
	served.Add(3)

	address := freeAddress(t)
	ctx, cancel := context.WithCancel(context.Background())
	stopped := telemetry.StartOps(ctx, address, registry, slog.New(slog.NewJSONHandler(io.Discard, nil)))

	status, metrics := get(t, "http://"+address+"/metrics")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, metrics, "orders_served_total 3")
	assert.Contains(t, metrics, "go_goroutines")

	status, profiles := get(t, "http://"+address+"/debug/pprof/")
	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, profiles, "goroutine")

	cancel()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("ops server did not stop")
	}
}

func TestStartOps_BusyAddressDoesNotBlock(t *testing.T) {
	t.Parallel()

	listener, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	defer func() { _ = listener.Close() }()

	stopped := telemetry.StartOps(context.Background(), listener.Addr().String(), telemetry.NewRegistry(), slog.New(slog.NewJSONHandler(io.Discard, nil)))

	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("ops server kept running on a busy address")
	}
}
