package handler_test

import (
	"bufio"
	"context"
	"fmt"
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

	server := httptest.NewServer(newGateway(t))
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
	assert.Equal(t, http.StatusForbidden, open(bearer(t, 1, auth.RoleCustomer)).StatusCode)

	stream := open(bearer(t, 100, auth.RoleOperator))
	require.Equal(t, http.StatusOK, stream.StatusCode)
	assert.Equal(t, "text/event-stream", stream.Header.Get("Content-Type"))

	lines := bufio.NewScanner(stream.Body)
	received := make(chan string, 1)
	go func() {
		for lines.Scan() {
			if strings.HasPrefix(lines.Text(), "data: ") {
				received <- strings.TrimPrefix(lines.Text(), "data: ")
				return
			}
		}
	}()

	version := 0
	require.Eventually(t, func() bool {
		version++
		feed.Publish(fmt.Appendf(nil, `{"type":"order.status_changed","order_id":900001,"version":%d}`, version))
		select {
		case got := <-received:
			return assert.Contains(t, got, `"order_id":900001`)
		default:
			return false
		}
	}, 3*time.Second, 20*time.Millisecond)
}

func TestGateway_EventFeedIsOffWithoutBroker(t *testing.T) {
	t.Parallel()

	gateway := handler.NewGatewayRouter(handler.GatewayDependencies{
		Tokens:         tokens,
		Orders:         http.NotFoundHandler(),
		Pages:          web.Handler(),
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

	gateway := newGateway(t)

	page := doAs(t, gateway, "", http.MethodGet, "/", "")
	require.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Header().Get("Content-Type"), "text/html")
	assert.Contains(t, page.Body.String(), "Экспресс-заказы")

	script := doAs(t, gateway, "", http.MethodGet, "/assets/app.js", "")
	require.Equal(t, http.StatusOK, script.Code)
	assert.Contains(t, script.Header().Get("Content-Type"), "javascript")
}
