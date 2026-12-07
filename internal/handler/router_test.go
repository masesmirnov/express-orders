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

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	_ "github.com/masesmirnov/express-orders/docs"
	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
)

const validOrder = `{"items":[{"name":"Keyboard","quantity":2,"price":500000},{"name":"Mouse","quantity":1,"price":150000}]}`

const tokenSecret = "test-secret-that-is-long-enough-32b"

var tokens = mustTokens()

func mustTokens() *auth.TokenManager {
	manager, err := auth.NewTokenManager(tokenSecret, time.Hour)
	if err != nil {
		panic(err)
	}
	return manager
}

func bearer(t *testing.T, userID int64, role auth.Role) string {
	t.Helper()

	token, err := tokens.Issue(auth.User{ID: userID, Role: role}, time.Now())
	require.NoError(t, err)
	return "Bearer " + token.AccessToken
}

func routerWith(orders *service.OrderService, pinger handler.Pinger, logger *slog.Logger, timeout time.Duration) http.Handler {
	return handler.NewRouter(handler.Dependencies{
		Orders:         orders,
		Addresses:      service.NewAddressService(memory.NewAddressRepository()),
		Auth:           auth.NewService(memory.NewUserRepository(), tokens),
		Tokens:         tokens,
		Storage:        pinger,
		Logger:         logger,
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: timeout,
	})
}

type storage struct {
	err error
}

func (s storage) Ping(context.Context) error {
	return s.err
}

func newRouter() http.Handler {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	return routerWith(service.NewOrderService(memory.NewOrderRepository(), nil), storage{}, logger, time.Second)
}

func do(t *testing.T, router http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	return doAs(t, router, bearer(t, 100, auth.RoleOperator), method, path, body)
}

func doAs(t *testing.T, router http.Handler, authorization, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()

	request := httptest.NewRequest(method, path, strings.NewReader(body))
	request.Header.Set("Content-Type", "application/json")
	if authorization != "" {
		request.Header.Set("Authorization", authorization)
	}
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

func TestUnknownRouteAnswersInTheCommonFormat(t *testing.T) {
	t.Parallel()

	router := newRouter()

	missing := do(t, router, http.MethodGet, "/no/such/page", "")
	require.Equal(t, http.StatusNotFound, missing.Code)
	assert.Equal(t, "ROUTE_NOT_FOUND", decode[handler.ErrorResponse](t, missing).Code)

	wrongMethod := do(t, router, http.MethodDelete, "/api/v1/orders/1", "")
	require.Equal(t, http.StatusMethodNotAllowed, wrongMethod.Code)
	assert.Equal(t, "METHOD_NOT_ALLOWED", decode[handler.ErrorResponse](t, wrongMethod).Code)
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
		{name: "data after the object", body: validOrder + `{}`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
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

			assert.Equal(t, "/api/v1/orders/1", response.Header().Get("Location"))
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
		{name: "unknown sort", query: "?sort=random", wantStatus: http.StatusBadRequest, wantCode: "INVALID_QUERY"},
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
	svc := service.NewOrderService(memory.NewOrderRepository(), nil)

	ready := do(t, routerWith(svc, storage{}, logger, time.Second), http.MethodGet, "/ready", "")
	require.Equal(t, http.StatusOK, ready.Code)
	assert.JSONEq(t, `{"status":"ready"}`, ready.Body.String())

	down := routerWith(svc, storage{err: errors.New("connection refused")}, logger, time.Second)
	notReady := do(t, down, http.MethodGet, "/ready", "")
	require.Equal(t, http.StatusServiceUnavailable, notReady.Code)
	assert.JSONEq(t, `{"error":"service is not ready","code":"NOT_READY"}`, notReady.Body.String())
}

func TestRequestTimeout(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router := routerWith(service.NewOrderService(brokenRepository{wait: true}, nil), storage{}, logger, 10*time.Millisecond)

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

type brokenRepository struct {
	order.Repository
	err   error
	panic bool
	wait  bool
}

func (r brokenRepository) List(ctx context.Context, _ order.ListFilter) ([]order.Order, error) {
	if r.panic {
		panic("storage exploded")
	}
	if r.wait {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return nil, r.err
}

func (r brokenRepository) Create(context.Context, order.Order) (order.Order, error) {
	return order.Order{}, r.err
}

func TestInternalErrorsAreNotExposed(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		repository brokenRepository
	}{
		{name: "unexpected error", repository: brokenRepository{err: errors.New("pq: password authentication failed")}},
		{name: "panic", repository: brokenRepository{panic: true}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			var logs bytes.Buffer
			router := routerWith(service.NewOrderService(tt.repository, nil), storage{}, slog.New(slog.NewJSONHandler(&logs, nil)), time.Second)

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
	router := routerWith(
		service.NewOrderService(memory.NewOrderRepository(), nil),
		storage{},
		slog.New(slog.NewJSONHandler(&logs, nil)),
		time.Second,
	)

	request := httptest.NewRequest(http.MethodGet, "/api/v1/orders/42", nil)
	request.Header.Set("X-Request-ID", "test-request-id")
	request.Header.Set("Authorization", bearer(t, 100, auth.RoleOperator))
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)

	assert.Equal(t, "test-request-id", response.Header().Get("X-Request-ID"))

	var entry map[string]any
	require.NoError(t, json.Unmarshal(logs.Bytes(), &entry))
	assert.Equal(t, http.MethodGet, entry["method"])
	assert.Equal(t, "/api/v1/orders/42", entry["path"])
	assert.EqualValues(t, http.StatusNotFound, entry["status"])
	assert.IsType(t, float64(0), entry["duration_ms"])
	assert.Equal(t, "test-request-id", entry["request_id"])
}

func TestRequestIDIsGenerated(t *testing.T) {
	t.Parallel()

	response := do(t, newRouter(), http.MethodGet, "/health", "")

	assert.Len(t, response.Header().Get("X-Request-ID"), 36)
}

func TestAPIDocs(t *testing.T) {
	t.Parallel()

	page := do(t, newRouter(), http.MethodGet, "/swagger/index.html", "")
	spec := do(t, newRouter(), http.MethodGet, "/swagger/doc.json", "")

	assert.Equal(t, http.StatusOK, page.Code)
	assert.Contains(t, page.Body.String(), "/swagger/doc.json")
	assert.Equal(t, http.StatusOK, spec.Code)
	assert.Contains(t, spec.Body.String(), `"/api/v1/orders/checkout"`)
}

func TestAuthentication(t *testing.T) {
	t.Parallel()

	expired, err := tokens.Issue(auth.User{ID: 1, Role: auth.RoleCustomer}, time.Now().Add(-2*time.Hour))
	require.NoError(t, err)

	tests := []struct {
		name          string
		authorization string
		wantStatus    int
	}{
		{name: "no header", authorization: "", wantStatus: http.StatusUnauthorized},
		{name: "another scheme", authorization: "Basic YW5uYTpwYXNz", wantStatus: http.StatusUnauthorized},
		{name: "garbage token", authorization: "Bearer not-a-token", wantStatus: http.StatusUnauthorized},
		{name: "expired token", authorization: "Bearer " + expired.AccessToken, wantStatus: http.StatusUnauthorized},
		{name: "valid token", authorization: bearer(t, 1, auth.RoleCustomer), wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := doAs(t, newRouter(), tt.authorization, http.MethodGet, "/api/v1/orders", "")

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantStatus == http.StatusUnauthorized {
				assert.Equal(t, "UNAUTHORIZED", decode[handler.ErrorResponse](t, response).Code)
				assert.Contains(t, response.Header().Get("WWW-Authenticate"), "Bearer")
			}
		})
	}
}

func TestAuthorization(t *testing.T) {
	t.Parallel()

	router := newRouter()
	anna := bearer(t, 1, auth.RoleCustomer)
	boris := bearer(t, 2, auth.RoleCustomer)
	operator := bearer(t, 100, auth.RoleOperator)

	created := doAs(t, router, anna, http.MethodPost, "/api/v1/orders", validOrder)
	require.Equal(t, http.StatusCreated, created.Code)
	assert.Equal(t, int64(1), decode[order.Order](t, created).CustomerID)
	require.Equal(t, http.StatusCreated, doAs(t, router, boris, http.MethodPost, "/api/v1/orders", validOrder).Code)

	tests := []struct {
		name          string
		authorization string
		method        string
		path          string
		body          string
		wantStatus    int
		wantCode      string
	}{
		{name: "owner reads the order", authorization: anna, method: http.MethodGet, path: "/api/v1/orders/1", wantStatus: http.StatusOK},
		{name: "owner reads the history", authorization: anna, method: http.MethodGet, path: "/api/v1/orders/1/history", wantStatus: http.StatusOK},
		{name: "another customer does not see the order", authorization: boris, method: http.MethodGet, path: "/api/v1/orders/1", wantStatus: http.StatusNotFound, wantCode: "ORDER_NOT_FOUND"},
		{name: "another customer does not see the history", authorization: boris, method: http.MethodGet, path: "/api/v1/orders/1/history", wantStatus: http.StatusNotFound, wantCode: "ORDER_NOT_FOUND"},
		{name: "operator reads any order", authorization: operator, method: http.MethodGet, path: "/api/v1/orders/1", wantStatus: http.StatusOK},
		{name: "customer cannot move the order forward", authorization: anna, method: http.MethodPatch, path: "/api/v1/orders/1/status", body: `{"status":"processing"}`, wantStatus: http.StatusForbidden, wantCode: "FORBIDDEN"},
		{name: "another customer cannot cancel the order", authorization: boris, method: http.MethodPatch, path: "/api/v1/orders/1/status", body: `{"status":"cancelled"}`, wantStatus: http.StatusNotFound, wantCode: "ORDER_NOT_FOUND"},
		{name: "owner cancels the order", authorization: anna, method: http.MethodPatch, path: "/api/v1/orders/1/status", body: `{"status":"cancelled"}`, wantStatus: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := doAs(t, router, tt.authorization, tt.method, tt.path, tt.body)

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
			}
		})
	}

	own := decode[[]order.Order](t, doAs(t, router, boris, http.MethodGet, "/api/v1/orders", ""))
	require.Len(t, own, 1)
	assert.Equal(t, int64(2), own[0].CustomerID)

	all := decode[[]order.Order](t, doAs(t, router, operator, http.MethodGet, "/api/v1/orders", ""))
	assert.Len(t, all, 2)
}

func TestRegisterAndLogin(t *testing.T) {
	t.Parallel()

	router := newRouter()
	credentials := `{"login":"anna","password":"correct-horse"}`

	registered := doAs(t, router, "", http.MethodPost, "/api/v1/auth/register", credentials)
	require.Equal(t, http.StatusCreated, registered.Code)
	assert.NotContains(t, registered.Body.String(), "password")
	assert.Equal(t, auth.RoleCustomer, decode[auth.User](t, registered).Role)

	tests := []struct {
		name       string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "login is taken", path: "/api/v1/auth/register", body: credentials, wantStatus: http.StatusConflict, wantCode: "LOGIN_TAKEN"},
		{name: "short password", path: "/api/v1/auth/register", body: `{"login":"boris","password":"short"}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "broken JSON", path: "/api/v1/auth/register", body: `{"login":`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
		{name: "wrong password", path: "/api/v1/auth/login", body: `{"login":"anna","password":"wrong-horse"}`, wantStatus: http.StatusUnauthorized, wantCode: "INVALID_CREDENTIALS"},
		{name: "unknown login", path: "/api/v1/auth/login", body: `{"login":"boris","password":"correct-horse"}`, wantStatus: http.StatusUnauthorized, wantCode: "INVALID_CREDENTIALS"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := doAs(t, router, "", http.MethodPost, tt.path, tt.body)

			require.Equal(t, tt.wantStatus, response.Code)
			assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
		})
	}

	loggedIn := doAs(t, router, "", http.MethodPost, "/api/v1/auth/login", credentials)
	require.Equal(t, http.StatusOK, loggedIn.Code)
	token := decode[auth.Token](t, loggedIn)
	assert.Equal(t, "Bearer", token.TokenType)

	created := doAs(t, router, "Bearer "+token.AccessToken, http.MethodPost, "/api/v1/orders", validOrder)
	require.Equal(t, http.StatusCreated, created.Code)
}

func TestCreateOrder_IdempotencyKey(t *testing.T) {
	t.Parallel()

	router := newRouter()
	send := func(key string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(http.MethodPost, "/api/v1/orders", strings.NewReader(validOrder))
		request.Header.Set("Authorization", bearer(t, 1, auth.RoleCustomer))
		request.Header.Set("Idempotency-Key", key)
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}

	first := decode[order.Order](t, send("retry-1"))
	repeat := decode[order.Order](t, send("retry-1"))
	other := decode[order.Order](t, send("retry-2"))

	assert.Equal(t, first.ID, repeat.ID)
	assert.NotEqual(t, first.ID, other.ID)

	tooLong := send(strings.Repeat("k", 129))
	require.Equal(t, http.StatusBadRequest, tooLong.Code)
	assert.Equal(t, "VALIDATION_ERROR", decode[handler.ErrorResponse](t, tooLong).Code)
}

func TestRequestCancelledByClient(t *testing.T) {
	t.Parallel()

	var logs bytes.Buffer
	router := routerWith(service.NewOrderService(brokenRepository{wait: true}, nil), storage{}, slog.New(slog.NewJSONHandler(&logs, nil)), time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	request := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/orders", nil)
	request.Header.Set("Authorization", bearer(t, 100, auth.RoleOperator))
	response := httptest.NewRecorder()

	router.ServeHTTP(response, request)

	require.Equal(t, 499, response.Code)
	assert.Equal(t, "REQUEST_CANCELLED", decode[handler.ErrorResponse](t, response).Code)
	assert.Contains(t, logs.String(), `"level":"INFO","msg":"request cancelled by client"`)
	assert.NotContains(t, logs.String(), `"level":"ERROR"`)
}

func TestBodyAboveLimitIsRejected(t *testing.T) {
	t.Parallel()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router := routerWith(service.NewOrderService(brokenRepository{err: errors.New("repository must not be called")}, nil), storage{}, logger, time.Second)
	body := `{"items":[{"name":"` + strings.Repeat("a", 1<<20) + `","quantity":1,"price":100}]}`

	response := do(t, router, http.MethodPost, "/api/v1/orders", body)

	require.Equal(t, http.StatusRequestEntityTooLarge, response.Code)
	assert.Equal(t, "PAYLOAD_TOO_LARGE", decode[handler.ErrorResponse](t, response).Code)
}

func TestCheckoutWithoutCatalogAndCart(t *testing.T) {
	t.Parallel()

	response := do(t, newRouter(), http.MethodPost, "/api/v1/orders/checkout", "")

	require.Equal(t, http.StatusServiceUnavailable, response.Code)
	assert.Equal(t, "CHECKOUT_UNAVAILABLE", decode[handler.ErrorResponse](t, response).Code)
}
