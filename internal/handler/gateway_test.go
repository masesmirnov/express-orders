package handler_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/test/bufconn"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/events"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
	"github.com/masesmirnov/express-orders/internal/grpcclient"
	"github.com/masesmirnov/express-orders/internal/grpcserver"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
	"github.com/masesmirnov/express-orders/internal/web"
)

type cartView struct {
	Items []struct {
		ProductID int64  `json:"product_id"`
		Name      string `json:"name"`
		Price     int64  `json:"price"`
		Quantity  int    `json:"quantity"`
		Subtotal  int64  `json:"subtotal"`
		Available bool   `json:"available"`
	} `json:"items"`
	TotalPrice    int64 `json:"total_price"`
	DeliveryPrice int64 `json:"delivery_price"`
}

type productView struct {
	ID    int64 `json:"id"`
	Stock int32 `json:"stock"`
}

func newGateway(t *testing.T) (http.Handler, *events.Hub) {
	t.Helper()

	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))

	backend := grpcserver.New(logger, prometheus.NewRegistry())
	products := memory.NewProductRepository(
		catalog.Product{ID: 1, Name: "Молоко 3,2%", Price: 8990, Stock: 10},
		catalog.Product{ID: 2, Name: "Шоколад тёмный", Price: 12990, Stock: 3},
	)
	catalogv1.RegisterCatalogServiceServer(backend, grpcserver.NewCatalogServer(catalog.NewService(products)))
	cartv1.RegisterCartServiceServer(backend, grpcserver.NewCartServer(cart.NewService(memory.NewCartRepository())))
	grpcserver.EnableHealth(backend)

	listener := bufconn.Listen(1 << 20)
	go func() { _ = backend.Serve(listener) }()
	t.Cleanup(backend.Stop)

	connection, err := grpcclient.Dial("passthrough:///bufnet", catalogv1.CatalogService_ServiceDesc.ServiceName,
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })

	catalogClient, cartClient := grpcclient.NewCatalog(connection), grpcclient.NewCart(connection)

	repository := memory.NewOrderRepository()
	addresses := memory.NewAddressRepository()
	checkout := &service.Checkout{
		Cart:           cartClient,
		Stock:          catalogClient,
		Addresses:      addresses,
		ReservationTTL: time.Minute,
		Logger:         logger,
	}
	worker := outbox.NewWorker(repository, map[string]outbox.Handler{
		outbox.KindReleaseReservation: func(ctx context.Context, message outbox.Message) error {
			return catalogClient.Release(ctx, message.Key)
		},
		outbox.KindRemoveFromCart: func(ctx context.Context, message outbox.Message) error {
			return checkout.RemoveFromCart(ctx, message.Payload)
		},
		outbox.KindOrderEvent: func(context.Context, outbox.Message) error {
			return nil
		},
	}, 5*time.Millisecond, logger, prometheus.NewRegistry())
	ctx, stop := context.WithCancel(context.Background())
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		worker.Run(ctx)
	}()
	t.Cleanup(func() {
		stop()
		<-stopped
	})

	orders := httptest.NewServer(handler.NewRouter(handler.Dependencies{
		Orders:         service.NewOrderService(repository, checkout),
		Addresses:      service.NewAddressService(addresses),
		Auth:           auth.NewService(memory.NewUserRepository(), tokens),
		Tokens:         tokens,
		Storage:        storage{},
		Logger:         logger,
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: 10 * time.Second,
	}))
	t.Cleanup(orders.Close)
	ordersURL, err := url.Parse(orders.URL)
	require.NoError(t, err)

	hub := events.NewHub()
	gateway := handler.NewGatewayRouter(handler.GatewayDependencies{
		Catalog: catalogClient,
		Cart:    cartClient,
		Tokens:  tokens,
		Orders:  handler.NewOrdersProxy(ordersURL, logger),
		Pages:   web.Handler("", "", ""),
		Events:  hub,
		Backends: handler.Pingers{
			grpcclient.NewHealth(connection, catalogv1.CatalogService_ServiceDesc.ServiceName),
			grpcclient.NewHealth(connection, cartv1.CartService_ServiceDesc.ServiceName),
			storage{},
		},
		Logger:         logger,
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: 10 * time.Second,
	})
	return gateway, hub
}

func gatewayWith(orders http.Handler, backends handler.Pinger, timeout time.Duration) http.Handler {
	return handler.NewGatewayRouter(handler.GatewayDependencies{
		Tokens:         tokens,
		Orders:         orders,
		Pages:          web.Handler("", "", ""),
		Backends:       backends,
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: timeout,
	})
}

func stockOf(t require.TestingT, gateway http.Handler, productID int64) int32 {
	response := httptest.NewRecorder()
	gateway.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/catalog/products", nil))
	require.Equal(t, http.StatusOK, response.Code)

	var products []productView
	require.NoError(t, json.NewDecoder(response.Body).Decode(&products))
	for _, product := range products {
		if product.ID == productID {
			return product.Stock
		}
	}
	require.Failf(t, "product is not in the catalog", "product id %d", productID)
	return 0
}

func TestGateway_Catalog(t *testing.T) {
	t.Parallel()

	gateway, _ := newGateway(t)

	tests := []struct {
		name       string
		query      string
		wantStatus int
		wantCount  int
	}{
		{name: "all products", query: "", wantStatus: http.StatusOK, wantCount: 2},
		{name: "one product per page", query: "?limit=1&offset=1", wantStatus: http.StatusOK, wantCount: 1},
		{name: "bad limit", query: "?limit=0", wantStatus: http.StatusBadRequest},
		{name: "limit above maximum", query: "?limit=500", wantStatus: http.StatusBadRequest},
		{name: "offset above int32", query: "?offset=2147483648", wantStatus: http.StatusBadRequest},
		{name: "sorting belongs to orders and is ignored here", query: "?sort=anything", wantStatus: http.StatusOK, wantCount: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			response := doAs(t, gateway, "", http.MethodGet, "/api/v1/catalog/products"+tt.query, "")

			require.Equal(t, tt.wantStatus, response.Code)
			if tt.wantStatus == http.StatusOK {
				assert.Len(t, decode[[]productView](t, response), tt.wantCount)
			}
		})
	}
}

func TestGateway_Cart(t *testing.T) {
	t.Parallel()

	gateway, _ := newGateway(t)
	anna := bearer(t, 1, auth.RoleCustomer)

	require.Equal(t, http.StatusUnauthorized, doAs(t, gateway, "", http.MethodGet, "/api/v1/cart", "").Code)

	added := doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/1", `{"quantity":2}`)
	require.Equal(t, http.StatusOK, added.Code)
	view := decode[cartView](t, added)
	require.Len(t, view.Items, 1)
	assert.Equal(t, "Молоко 3,2%", view.Items[0].Name)
	assert.Equal(t, int64(17980), view.Items[0].Subtotal)
	assert.True(t, view.Items[0].Available)
	assert.Equal(t, int64(17980), view.TotalPrice)

	tooMany := decode[cartView](t, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/2", `{"quantity":5}`))
	require.Len(t, tooMany.Items, 2)
	assert.False(t, tooMany.Items[1].Available)

	failures := []struct {
		name       string
		method     string
		path       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{name: "unknown product", method: http.MethodPut, path: "/api/v1/cart/items/99", body: `{"quantity":1}`, wantStatus: http.StatusNotFound, wantCode: "PRODUCT_NOT_FOUND"},
		{name: "quantity above maximum", method: http.MethodPut, path: "/api/v1/cart/items/1", body: `{"quantity":100}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "negative quantity", method: http.MethodPut, path: "/api/v1/cart/items/1", body: `{"quantity":-1}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "quantity above int32", method: http.MethodPut, path: "/api/v1/cart/items/1", body: `{"quantity":4294967297}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "negative quantity of an unknown product", method: http.MethodPut, path: "/api/v1/cart/items/99", body: `{"quantity":-4294967295}`, wantStatus: http.StatusBadRequest, wantCode: "VALIDATION_ERROR"},
		{name: "bad product id", method: http.MethodPut, path: "/api/v1/cart/items/milk", body: `{"quantity":1}`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_ID"},
		{name: "broken JSON", method: http.MethodPut, path: "/api/v1/cart/items/1", body: `{"quantity":`, wantStatus: http.StatusBadRequest, wantCode: "INVALID_JSON"},
	}
	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			response := doAs(t, gateway, anna, tt.method, tt.path, tt.body)

			require.Equal(t, tt.wantStatus, response.Code)
			assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
		})
	}

	removed := decode[cartView](t, doAs(t, gateway, anna, http.MethodDelete, "/api/v1/cart/items/2", ""))
	require.Len(t, removed.Items, 1)

	require.Equal(t, http.StatusNoContent, doAs(t, gateway, anna, http.MethodDelete, "/api/v1/cart", "").Code)
	assert.Empty(t, decode[cartView](t, doAs(t, gateway, anna, http.MethodGet, "/api/v1/cart", "")).Items)
}

func TestGateway_CheckoutReservesStock(t *testing.T) {
	t.Parallel()

	gateway, _ := newGateway(t)
	anna := bearer(t, 1, auth.RoleCustomer)
	operator := bearer(t, 100, auth.RoleOperator)

	empty := doAs(t, gateway, anna, http.MethodPost, "/api/v1/orders/checkout", "")
	require.Equal(t, http.StatusBadRequest, empty.Code)
	assert.Equal(t, "EMPTY_CART", decode[handler.ErrorResponse](t, empty).Code)

	require.Equal(t, http.StatusOK, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/1", `{"quantity":4}`).Code)
	require.Equal(t, http.StatusOK, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/2", `{"quantity":1}`).Code)

	inCart := decode[cartView](t, doAs(t, gateway, anna, http.MethodGet, "/api/v1/cart", ""))
	assert.Equal(t, int64(order.DeliveryFee), inCart.DeliveryPrice)

	added := doAs(t, gateway, anna, http.MethodPost, "/api/v1/addresses", `{"label":"Дом","line":" Садовая улица, 7 ","entrance":"2","floor":"5"}`)
	require.Equal(t, http.StatusCreated, added.Code)
	home := decode[order.Address](t, added)
	assert.Equal(t, []order.Address{home}, decode[[]order.Address](t, doAs(t, gateway, anna, http.MethodGet, "/api/v1/addresses", "")))
	assert.Empty(t, decode[[]order.Address](t, doAs(t, gateway, operator, http.MethodGet, "/api/v1/addresses", "")))

	foreign := doAs(t, gateway, operator, http.MethodPost, "/api/v1/orders/checkout", fmt.Sprintf(`{"address_id":%d}`, home.ID))
	require.Equal(t, http.StatusNotFound, foreign.Code)
	assert.Equal(t, "ADDRESS_NOT_FOUND", decode[handler.ErrorResponse](t, foreign).Code)

	placed := doAs(t, gateway, anna, http.MethodPost, "/api/v1/orders/checkout", fmt.Sprintf(`{"address_id":%d,"comment":"Домофон не работает"}`, home.ID))
	require.Equal(t, http.StatusCreated, placed.Code)
	assert.Equal(t, "/api/v1/orders/1", placed.Header().Get("Location"))
	created := decode[order.Order](t, placed)
	assert.Equal(t, int64(4*8990+12990), created.TotalPrice)
	assert.Equal(t, int64(order.DeliveryFee), created.DeliveryPrice)
	assert.Equal(t, order.Delivery{Address: "Садовая улица, 7", Entrance: "2", Floor: "5", Comment: "Домофон не работает"}, created.Delivery)

	require.Equal(t, http.StatusNoContent, doAs(t, gateway, anna, http.MethodDelete, fmt.Sprintf("/api/v1/addresses/%d", home.ID), "").Code)
	stored := decode[order.Order](t, doAs(t, gateway, anna, http.MethodGet, "/api/v1/orders/1", ""))
	assert.Equal(t, created.Delivery, stored.Delivery)
	require.Len(t, created.Items, 2)
	assert.Equal(t, "Молоко 3,2%", created.Items[0].Name)
	assert.Equal(t, int64(1), created.Items[0].ProductID)

	assert.Equal(t, int32(6), stockOf(t, gateway, 1))
	assert.Equal(t, int32(2), stockOf(t, gateway, 2))
	assert.Empty(t, decode[cartView](t, doAs(t, gateway, anna, http.MethodGet, "/api/v1/cart", "")).Items)

	require.Equal(t, http.StatusOK, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/2", `{"quantity":3}`).Code)
	short := doAs(t, gateway, anna, http.MethodPost, "/api/v1/orders/checkout", "")
	require.Equal(t, http.StatusConflict, short.Code)
	assert.Equal(t, "OUT_OF_STOCK", decode[handler.ErrorResponse](t, short).Code)
	assert.Equal(t, int32(2), stockOf(t, gateway, 2))

	cancelled := doAs(t, gateway, anna, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"cancelled"}`)
	require.Equal(t, http.StatusOK, cancelled.Code)
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, int32(10), stockOf(c, gateway, 1))
		assert.Equal(c, int32(3), stockOf(c, gateway, 2))
	}, time.Second, 10*time.Millisecond)
}

func TestGateway_ProxiesToOrders(t *testing.T) {
	t.Parallel()

	gateway, _ := newGateway(t)

	registered := doAs(t, gateway, "", http.MethodPost, "/api/v1/auth/register", `{"login":"anna","password":"correct-horse"}`)
	require.Equal(t, http.StatusCreated, registered.Code)
	assert.Len(t, registered.Header().Values("X-Request-ID"), 1)

	loggedIn := doAs(t, gateway, "", http.MethodPost, "/api/v1/auth/login", `{"login":"anna","password":"correct-horse"}`)
	require.Equal(t, http.StatusOK, loggedIn.Code)
	token := "Bearer " + decode[auth.Token](t, loggedIn).AccessToken

	require.Equal(t, http.StatusCreated, doAs(t, gateway, token, http.MethodPost, "/api/v1/orders", validOrder).Code)
	require.Equal(t, http.StatusOK, doAs(t, gateway, token, http.MethodGet, "/api/v1/orders/1", "").Code)
	require.Equal(t, http.StatusUnauthorized, doAs(t, gateway, "", http.MethodGet, "/api/v1/orders", "").Code)
	require.Equal(t, http.StatusOK, doAs(t, gateway, "", http.MethodGet, "/ready", "").Code)
	require.Equal(t, http.StatusOK, doAs(t, gateway, "", http.MethodGet, "/health", "").Code)
}

func TestGateway_OrdersProxyErrors(t *testing.T) {
	t.Parallel()

	released := make(chan struct{})
	slow := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-released:
		}
	}))
	t.Cleanup(slow.Close)
	t.Cleanup(func() { close(released) })
	down := httptest.NewServer(http.NotFoundHandler())
	down.Close()

	tests := []struct {
		name       string
		target     string
		wantStatus int
		wantCode   string
	}{
		{name: "order service is too slow", target: slow.URL, wantStatus: http.StatusGatewayTimeout, wantCode: "TIMEOUT"},
		{name: "order service is down", target: down.URL, wantStatus: http.StatusServiceUnavailable, wantCode: "SERVICE_UNAVAILABLE"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			target, err := url.Parse(tt.target)
			require.NoError(t, err)
			logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
			gateway := gatewayWith(handler.NewOrdersProxy(target, logger), storage{}, 50*time.Millisecond)

			response := doAs(t, gateway, "", http.MethodGet, "/api/v1/orders", "")

			require.Equal(t, tt.wantStatus, response.Code)
			assert.Equal(t, tt.wantCode, decode[handler.ErrorResponse](t, response).Code)
		})
	}
}

func TestGateway_Ready(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		backends   handler.Pingers
		wantStatus int
		wantBody   string
	}{
		{name: "all backends answer", backends: handler.Pingers{storage{}, storage{}}, wantStatus: http.StatusOK, wantBody: `{"status":"ready"}`},
		{
			name:       "one backend is down",
			backends:   handler.Pingers{storage{}, storage{err: errors.New("connection refused")}},
			wantStatus: http.StatusServiceUnavailable,
			wantBody:   `{"error":"service is not ready","code":"NOT_READY"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			gateway := gatewayWith(http.NotFoundHandler(), tt.backends, time.Second)

			response := doAs(t, gateway, "", http.MethodGet, "/ready", "")

			require.Equal(t, tt.wantStatus, response.Code)
			assert.JSONEq(t, tt.wantBody, response.Body.String())
		})
	}
}

func TestGateway_WrongMethodOnGatewayRoute(t *testing.T) {
	t.Parallel()

	orders := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the request reached the order service")
	})
	gateway := gatewayWith(orders, storage{}, time.Second)

	response := doAs(t, gateway, bearer(t, 1, auth.RoleCustomer), http.MethodPost, "/api/v1/cart", "")

	require.Equal(t, http.StatusMethodNotAllowed, response.Code)
	assert.Equal(t, "METHOD_NOT_ALLOWED", decode[handler.ErrorResponse](t, response).Code)
}

func TestGateway_AbortedProxyIsNotTurnedIntoError(t *testing.T) {
	t.Parallel()

	orders := http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic(http.ErrAbortHandler)
	})
	gateway := gatewayWith(orders, storage{}, time.Second)
	request := httptest.NewRequest(http.MethodGet, "/api/v1/orders", nil)
	response := httptest.NewRecorder()

	serve := func() { gateway.ServeHTTP(response, request) }

	assert.PanicsWithValue(t, http.ErrAbortHandler, serve)
	assert.Empty(t, response.Body.String())
}

func TestGateway_PanicAfterResponseStarted(t *testing.T) {
	t.Parallel()

	orders := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusAccepted)
		panic("connection to the order service broke")
	})
	gateway := gatewayWith(orders, storage{}, time.Second)

	response := doAs(t, gateway, "", http.MethodGet, "/api/v1/orders", "")

	assert.Equal(t, http.StatusAccepted, response.Code)
	assert.Empty(t, response.Body.String())
}
