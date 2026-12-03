package handler_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/propagation"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"

	"github.com/masesmirnov/express-orders/internal/auth"
)

var recordedSpans = tracetest.NewInMemoryExporter()

func TestMain(m *testing.M) {
	otel.SetTracerProvider(sdktrace.NewTracerProvider(sdktrace.WithSyncer(recordedSpans)))
	otel.SetTextMapPropagator(propagation.TraceContext{})
	os.Exit(m.Run())
}

func spanNames(traceID string) map[string]bool {
	names := map[string]bool{}
	for _, span := range recordedSpans.GetSpans() {
		if span.SpanContext.TraceID().String() == traceID {
			names[span.Name] = true
		}
	}
	return names
}

func TestGateway_OneTraceCoversServicesAndOutbox(t *testing.T) {
	t.Parallel()

	const traceID = "7a1e0c1e5f0c3a528d6f4c1e9d0b6c1f"
	gateway, _ := newGateway(t)
	traced := func(authorization, method, path, body string) int {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		request.Header.Set("Content-Type", "application/json")
		request.Header.Set("Authorization", authorization)
		request.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
		response := httptest.NewRecorder()
		gateway.ServeHTTP(response, request)
		return response.Code
	}
	anna, operator := bearer(t, 1, auth.RoleCustomer), bearer(t, 100, auth.RoleOperator)

	require.Equal(t, http.StatusOK, traced(anna, http.MethodPut, "/api/v1/cart/items/1", `{"quantity":2}`))
	require.Equal(t, http.StatusCreated, traced(anna, http.MethodPost, "/api/v1/orders/checkout", ""))
	require.Equal(t, http.StatusOK, traced(operator, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"cancelled"}`))

	want := []string{
		"PUT /api/v1/cart/items/{product_id}",
		"POST /api/v1/orders/checkout",
		"PATCH /api/v1/orders/{id}/status",
		"cart.v1.CartService/SetItem",
		"cart.v1.CartService/GetCart",
		"catalog.v1.CatalogService/ReserveStock",
		"catalog.v1.CatalogService/ReleaseStock",
		"outbox order_event",
		"outbox release_reservation",
	}
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		names := spanNames(traceID)
		for _, name := range want {
			assert.True(c, names[name], "span %q is missing from the trace", name)
		}
	}, 2*time.Second, 10*time.Millisecond)
	assert.False(t, spanNames(traceID)["grpc.health.v1.Health/Check"])
}

func TestProbesAreNotTraced(t *testing.T) {
	t.Parallel()

	const traceID = "11111111111111112222222222222222"
	router := newRouter()
	for _, path := range []string{"/health", "/ready"} {
		request := httptest.NewRequest(http.MethodGet, path, nil)
		request.Header.Set("traceparent", "00-"+traceID+"-00f067aa0ba902b7-01")
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		require.Equal(t, http.StatusOK, response.Code)
	}

	assert.Empty(t, spanNames(traceID))
}
