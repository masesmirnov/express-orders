package handler_test

import (
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
)

func TestMetrics_CountRequestsByRoutePattern(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	router := handler.NewRouter(handler.Dependencies{
		Orders:         service.NewOrderService(memory.NewOrderRepository(), nil),
		Auth:           auth.NewService(memory.NewUserRepository(), tokens),
		Tokens:         tokens,
		Storage:        storage{},
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Metrics:        registry,
		RequestTimeout: time.Second,
	})

	require.Equal(t, http.StatusCreated, do(t, router, http.MethodPost, "/api/v1/orders", validOrder).Code)
	require.Equal(t, http.StatusOK, do(t, router, http.MethodGet, "/api/v1/orders/1", "").Code)
	require.Equal(t, http.StatusNotFound, do(t, router, http.MethodGet, "/api/v1/orders/2", "").Code)
	require.Equal(t, http.StatusNotFound, do(t, router, http.MethodGet, "/api/v1/orders/3", "").Code)
	require.Equal(t, http.StatusUnauthorized, doAs(t, router, "", http.MethodGet, "/api/v1/orders", "").Code)
	require.Equal(t, http.StatusNotFound, do(t, router, http.MethodGet, "/no/such/page", "").Code)
	require.Equal(t, http.StatusMethodNotAllowed, do(t, router, "BREW", "/health", "").Code)

	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
		# HELP http_requests_total HTTP requests by method, route and response status.
		# TYPE http_requests_total counter
		http_requests_total{method="GET",route="/api/v1/orders",status="401"} 1
		http_requests_total{method="GET",route="/api/v1/orders/{id}",status="200"} 1
		http_requests_total{method="GET",route="/api/v1/orders/{id}",status="404"} 2
		http_requests_total{method="GET",route="other",status="404"} 1
		http_requests_total{method="OTHER",route="other",status="405"} 1
		http_requests_total{method="POST",route="/api/v1/orders",status="201"} 1
	`), "http_requests_total"))

	observed, err := testutil.GatherAndCount(registry, "http_request_duration_seconds")
	require.NoError(t, err)
	assert.Equal(t, 5, observed)
}
