package telemetry_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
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

func servesMetric(address, marker string, stopped <-chan struct{}) bool {
	client := http.Client{Timeout: time.Second}
	deadline := time.After(2 * time.Second)
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-stopped:
			return false
		case <-deadline:
			return false
		case <-ticker.C:
		}
		response, err := client.Get("http://" + address + "/metrics")
		if err != nil {
			continue
		}
		body, err := io.ReadAll(response.Body)
		_ = response.Body.Close()
		if err == nil && strings.Contains(string(body), marker) {
			return true
		}
	}
}

func startOps(t *testing.T, registry *prometheus.Registry, marker string) (string, context.CancelFunc, <-chan struct{}) {
	t.Helper()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	for range 5 {
		address := freeAddress(t)
		ctx, cancel := context.WithCancel(context.Background())
		stopped := telemetry.StartOps(ctx, address, registry, logger)
		if servesMetric(address, marker, stopped) {
			t.Cleanup(cancel)
			return address, cancel, stopped
		}
		cancel()
		<-stopped
	}
	t.Fatal("ops server did not start on a free address")
	return "", nil, nil
}

type failingCollector struct {
	desc *prometheus.Desc
}

func (c failingCollector) Describe(descs chan<- *prometheus.Desc) {
	descs <- c.desc
}

func (c failingCollector) Collect(metrics chan<- prometheus.Metric) {
	metrics <- prometheus.NewInvalidMetric(c.desc, errors.New("source is unavailable"))
}

func TestStartOps(t *testing.T) {
	t.Parallel()

	registry := telemetry.NewRegistry()
	served := prometheus.NewCounter(prometheus.CounterOpts{Name: "orders_served_total", Help: "Orders served."})
	registry.MustRegister(served)
	served.Add(3)

	address, cancel, stopped := startOps(t, registry, "orders_served_total 3")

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

func TestStartOps_FailingCollectorKeepsOtherMetrics(t *testing.T) {
	t.Parallel()

	registry := telemetry.NewRegistry()
	paid := prometheus.NewCounter(prometheus.CounterOpts{Name: "orders_paid_total", Help: "Orders paid."})
	registry.MustRegister(paid, failingCollector{
		desc: prometheus.NewDesc("orders_broken_total", "Metric whose source fails.", nil, nil),
	})
	paid.Add(2)
	address, _, _ := startOps(t, registry, "orders_paid_total 2")

	status, metrics := get(t, "http://"+address+"/metrics")

	assert.Equal(t, http.StatusOK, status)
	assert.Contains(t, metrics, "orders_paid_total 2")
	assert.Contains(t, metrics, "go_goroutines")
	assert.NotContains(t, metrics, "orders_broken_total")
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
