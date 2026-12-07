package handler_test

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/web"
)

func TestGateway_EventFeed(t *testing.T) {
	t.Parallel()

	gateway, hub := newGateway(t)
	server := httptest.NewServer(gateway)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	open := func(authorization string) *http.Response {
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/events/stream", nil)
		require.NoError(t, err)
		if authorization != "" {
			request.Header.Set("Authorization", authorization)
		}
		response, err := http.DefaultClient.Do(request)
		require.NoError(t, err)
		t.Cleanup(func() { _ = response.Body.Close() })
		return response
	}

	assert.Equal(t, http.StatusUnauthorized, open("").StatusCode)

	stream := open(bearer(t, 100, auth.RoleOperator))
	require.Equal(t, http.StatusOK, stream.StatusCode)
	assert.Equal(t, "text/event-stream", stream.Header.Get("Content-Type"))
	own := open(bearer(t, 1, auth.RoleCustomer))
	require.Equal(t, http.StatusOK, own.StatusCode)

	hub.Publish([]byte(`{"type":"order.status_changed","order_id":900001,"customer_id":2,"version":1}`))
	hub.Publish([]byte(`{"type":"order.status_changed","order_id":900002,"customer_id":1,"version":1}`))

	first := func(response *http.Response) string {
		lines := bufio.NewScanner(response.Body)
		for lines.Scan() {
			if got, found := strings.CutPrefix(lines.Text(), "data: "); found {
				return got
			}
		}
		t.Fatalf("the stream ended without an event: %v", lines.Err())
		return ""
	}
	assert.Contains(t, first(stream), `"order_id":900001`)
	assert.Contains(t, first(own), `"order_id":900002`)
}

func TestGateway_EventFeedEndsWhenHubCloses(t *testing.T) {
	t.Parallel()

	gateway, hub := newGateway(t)
	server := httptest.NewServer(gateway)
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/api/v1/events/stream", nil)
	require.NoError(t, err)
	request.Header.Set("Authorization", bearer(t, 100, auth.RoleOperator))
	stream, err := http.DefaultClient.Do(request)
	require.NoError(t, err)
	defer func() { _ = stream.Body.Close() }()
	require.Equal(t, http.StatusOK, stream.StatusCode)

	hub.Close()

	_, err = io.ReadAll(stream.Body)
	assert.NoError(t, err)
}

func TestGateway_EventFeedIsOffWithoutBroker(t *testing.T) {
	t.Parallel()

	gateway := handler.NewGatewayRouter(handler.GatewayDependencies{
		Tokens:         tokens,
		Orders:         http.NotFoundHandler(),
		Pages:          web.Handler("", "", ""),
		Backends:       storage{},
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: time.Second,
	})

	response := doAs(t, gateway, bearer(t, 100, auth.RoleOperator), http.MethodGet, "/api/v1/events/stream", "")

	require.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Equal(t, "EVENTS_UNAVAILABLE", decode[handler.ErrorResponse](t, response).Code)
}

func TestGateway_ServesPages(t *testing.T) {
	t.Parallel()

	gateway, _ := newGateway(t)

	page := doAs(t, gateway, "", http.MethodGet, "/", "")
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, page.Body.String(), "/assets/shop.js")

	console := doAs(t, gateway, "", http.MethodGet, "/console/", "")
	require.Equal(t, http.StatusOK, console.Code)
	assert.Contains(t, console.Body.String(), "/assets/console.js")

	for _, path := range []string{"/assets/shop.js", "/assets/pictures.js", "/assets/console.js"} {
		script := doAs(t, gateway, "", http.MethodGet, path, "")
		require.Equal(t, http.StatusOK, script.Code)
		assert.Contains(t, script.Header().Get("Content-Type"), "javascript")
	}
}
