package handler_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
)

const validOrder = `{"items":[{"name":"Keyboard","quantity":2,"price":500000},{"name":"Mouse","quantity":1,"price":150000}]}`

type storage struct {
	err error
}

func (s storage) Ping(context.Context) error {
	return s.err
}

func newRouter() http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return handler.NewRouter(service.NewOrderService(memory.NewOrderRepository()), storage{}, logger, time.Second)
}

func do(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

func decode[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()

	var value T
	require.Equal(t, "application/json", response.Header().Get("Content-Type"))
	require.NoError(t, json.NewDecoder(response.Body).Decode(&value))
	return value
}

func TestHealth(t *testing.T) {
	t.Parallel()

	response := do(t, newRouter(), http.MethodGet, "/health", "")

	require.Equal(t, http.StatusOK, response.Code)
	assert.JSONEq(t, `{"status":"ok"}`, response.Body.String())
}

func TestCreateOrder(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "valid order", body: validOrder, wantStatus: http.StatusCreated},
		{name: "broken JSON", body: `{"items":`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
		{name: "wrong field type", body: `{"items":"keyboard"}`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
		{name: "empty body", body: ``, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
		{name: "no items", body: `{"items":[]}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{
			name:       "empty name",
			body:       `{"items":[{"name":"","quantity":1,"price":100}]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "VALIDATION_ERROR",
		},
		{
			name:       "zero quantity",
			body:       `{"items":[{"name":"Mouse","quantity":0,"price":100}]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "VALIDATION_ERROR",
		},
		{
			name:       "negative price",
			body:       `{"items":[{"name":"Mouse","quantity":1,"price":-5}]}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "VALIDATION_ERROR",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := do(t, newRouter(), http.MethodPost, "/api/v1/orders", tt.body)

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode != "" {
				got := decode[handler.ErrorResponse](t, response)
				assert.Equal(t, tt.wantCode, got.Code)
				assert.NotEmpty(t, got.Error)
				return
			}

			got := decode[order.Order](t, response)
			assert.Equal(t, int64(1), got.ID)
			assert.Len(t, got.Items, 2)
			assert.Equal(t, int64(1150000), got.TotalPrice)
			assert.Equal(t, order.StatusNew, got.Status)
			assert.False(t, got.CreatedAt.IsZero())
		})
	}
}

func TestListOrders(t *testing.T) {
	t.Parallel()

	router := newRouter()

	empty := do(t, router, http.MethodGet, "/api/v1/orders", "")
	require.Equal(t, http.StatusOK, empty.Code)
	assert.JSONEq(t, `[]`, empty.Body.String())

	do(t, router, http.MethodPost, "/api/v1/orders", validOrder)
	do(t, router, http.MethodPost, "/api/v1/orders", validOrder)

	do(t, router, http.MethodPatch, "/api/v1/orders/2/status", `{"status":"processing"}`)

	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantCode   string
		wantIDs    []int64
	}{
		{name: "all orders", query: "", wantStatus: http.StatusOK, wantIDs: []int64{1, 2}},
		{name: "page size", query: "?limit=1", wantStatus: http.StatusOK, wantIDs: []int64{1}},
		{name: "offset", query: "?limit=1&offset=1", wantStatus: http.StatusOK, wantIDs: []int64{2}},
		{name: "by status", query: "?status=processing", wantStatus: http.StatusOK, wantIDs: []int64{2}},
		{name: "zero limit", query: "?limit=0", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "limit above maximum", query: "?limit=201", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "limit is not a number", query: "?limit=ten", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "negative offset", query: "?offset=-1", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
		{name: "unknown status", query: "?status=shipped", wantStatus: http.StatusBadRequest, wantCode: "INVALID_STATUS"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := do(t, router, http.MethodGet, "/api/v1/orders"+tt.query, "")

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
				return
			}
			ids := make([]int64, 0)
			for _, item := range decode[[]order.Order](t, response) {
				ids = append(ids, item.ID)
			}
			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestReady(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	svc := service.NewOrderService(memory.NewOrderRepository())

	ready := do(t, handler.NewRouter(svc, storage{}, logger, time.Second), http.MethodGet, "/ready", "")
	require.Equal(t, http.StatusOK, ready.Code)
	assert.JSONEq(t, `{"status":"ready"}`, ready.Body.String())

	down := handler.NewRouter(svc, storage{err: errors.New("connection refused")}, logger, time.Second)
	notReady := do(t, down, http.MethodGet, "/ready", "")
	require.Equal(t, http.StatusServiceUnavailable, notReady.Code)
	assert.JSONEq(t, `{"error":"storage is unavailable","code":"NOT_READY"}`, notReady.Body.String())
}

func TestRequestTimeout(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router := handler.NewRouter(failingService{wait: true}, storage{}, logger, 10*time.Millisecond)

	response := do(t, router, http.MethodGet, "/api/v1/orders", "")

	require.Equal(t, http.StatusGatewayTimeout, response.Code)
	assert.Equal(t, "TIMEOUT", decode[handler.ErrorResponse](t, response).Code)
}

func TestGetOrder(t *testing.T) {
	t.Parallel()

	router := newRouter()
	do(t, router, http.MethodPost, "/api/v1/orders", validOrder)

	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantCode   string
	}{
		{name: "existing order", path: "/api/v1/orders/1", wantStatus: http.StatusOK},
		{name: "missing order", path: "/api/v1/orders/2", wantStatus: http.StatusNotFound, wantCode: "ORDER_NOT_FOUND"},
		{name: "id is not a number", path: "/api/v1/orders/abc", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ID"},
		{name: "zero id", path: "/api/v1/orders/0", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ID"},
		{name: "negative id", path: "/api/v1/orders/-1", wantStatus: http.StatusBadRequest, wantCode: "INVALID_ID"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := do(t, router, http.MethodGet, tt.path, "")

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
				return
			}
			assert.Equal(t, int64(1), decode[order.Order](t, response).ID)
		})
	}
}

func TestUpdateOrderStatus(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "allowed transition", path: "/api/v1/orders/1/status", body: `{"status":"processing"}`, wantStatus: http.StatusOK},
		{
			name:       "forbidden transition",
			path:       "/api/v1/orders/1/status",
			body:       `{"status":"completed"}`,
			wantStatus: http.StatusConflict,
			wantCode:   "INVALID_STATUS_TRANSITION",
		},
		{
			name:       "unknown status",
			path:       "/api/v1/orders/1/status",
			body:       `{"status":"shipped"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_STATUS",
		},
		{
			name:       "missing status",
			path:       "/api/v1/orders/1/status",
			body:       `{}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_STATUS",
		},
		{
			name:       "broken JSON",
			path:       "/api/v1/orders/1/status",
			body:       `{"status":`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_JSON",
		},
		{
			name:       "missing order",
			path:       "/api/v1/orders/7/status",
			body:       `{"status":"processing"}`,
			wantStatus: http.StatusNotFound,
			wantCode:   "ORDER_NOT_FOUND",
		},
		{
			name:       "id is not a number",
			path:       "/api/v1/orders/abc/status",
			body:       `{"status":"processing"}`,
			wantStatus: http.StatusBadRequest,
			wantCode:   "INVALID_ID",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			router := newRouter()
			do(t, router, http.MethodPost, "/api/v1/orders", validOrder)

			response := do(t, router, http.MethodPatch, tt.path, tt.body)

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
				return
			}
			assert.Equal(t, order.StatusProcessing, decode[order.Order](t, response).Status)
		})
	}
}

func TestFinalStatusCannotBeChanged(t *testing.T) {
	t.Parallel()

	router := newRouter()
	do(t, router, http.MethodPost, "/api/v1/orders", validOrder)
	require.Equal(t, http.StatusOK, do(t, router, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"cancelled"}`).Code)

	response := do(t, router, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"processing"}`)

	require.Equal(t, http.StatusConflict, response.Code)
	assert.Equal(t, "INVALID_STATUS_TRANSITION", decode[handler.ErrorResponse](t, response).Code)
}

func TestOrderHistory(t *testing.T) {
	t.Parallel()

	router := newRouter()
	do(t, router, http.MethodPost, "/api/v1/orders", validOrder)
	do(t, router, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"processing"}`)
	do(t, router, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"completed"}`)

	response := do(t, router, http.MethodGet, "/api/v1/orders/1/history", "")

	require.Equal(t, http.StatusOK, response.Code)
	history := decode[[]order.StatusChange](t, response)
	require.Len(t, history, 3)
	assert.Equal(t, order.StatusNew, history[0].Status)
	assert.Equal(t, order.StatusProcessing, history[1].Status)
	assert.Equal(t, order.StatusCompleted, history[2].Status)

	missing := do(t, router, http.MethodGet, "/api/v1/orders/2/history", "")
	require.Equal(t, http.StatusNotFound, missing.Code)
	assert.Equal(t, "ORDER_NOT_FOUND", decode[handler.ErrorResponse](t, missing).Code)
}

type failingService struct {
	handler.OrderService
	err   error
	panic bool
	wait  bool
}

func (s failingService) List(ctx context.Context, _ order.ListFilter) ([]order.Order, error) {
	if s.panic {
		panic("storage exploded")
	}
	if s.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, s.err
}

func TestInternalErrorsAreNotExposed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		service failingService
	}{
		{name: "unexpected error", service: failingService{err: errors.New("pq: password authentication failed")}},
		{name: "panic", service: failingService{panic: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			router := handler.NewRouter(tt.service, storage{}, slog.New(slog.NewJSONHandler(&logs, nil)), time.Second)

			response := do(t, router, http.MethodGet, "/api/v1/orders", "")

			require.Equal(t, http.StatusInternalServerError, response.Code)
			assert.JSONEq(t, `{"error":"internal server error","code":"INTERNAL_ERROR"}`, response.Body.String())
			assert.Contains(t, logs.String(), `"level":"ERROR"`)
			assert.Contains(t, logs.String(), `"status":500`)
		})
	}
}

func TestRequestLog(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	router := handler.NewRouter(
		service.NewOrderService(memory.NewOrderRepository()),
		storage{},
		slog.New(slog.NewJSONHandler(&logs, nil)),
		time.Second,
	)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/orders/42", nil)
	request.Header.Set("X-Request-ID", "test-request-id")
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	assert.Equal(t, "test-request-id", response.Header().Get("X-Request-ID"))

	var entry map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &entry))
	assert.Equal(t, http.MethodGet, entry["method"])
	assert.Equal(t, "/api/v1/orders/42", entry["path"])
	assert.EqualValues(t, http.StatusNotFound, entry["status"])
	assert.NotEmpty(t, entry["duration"])
	assert.Equal(t, "test-request-id", entry["request_id"])
}

func TestRequestIDIsGenerated(t *testing.T) {
	t.Parallel()

	response := do(t, newRouter(), http.MethodGet, "/health", "")

	assert.Len(t, response.Header().Get("X-Request-ID"), 36)
}

func TestSwaggerUI(t *testing.T) {
	t.Parallel()

	response := do(t, newRouter(), http.MethodGet, "/swagger/index.html", "")

	assert.Equal(t, http.StatusOK, response.Code)
}
