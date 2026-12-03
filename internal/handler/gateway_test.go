package handler_test

import (
	"context"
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
	TotalPrice int64 `json:"total_price"`
}

type productView struct {
	ID    int64 `json:"id"`
	Stock int32 `json:"stock"`
}

var feed = events.NewHub()

func newGateway(t *testing.T) http.Handler {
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
	checkout := &service.Checkout{
		Cart:           cartClient,
		Stock:          catalogClient,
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
		Auth:           auth.NewService(memory.NewUserRepository(), tokens),
		Tokens:         tokens,
		Storage:        storage{},
		Logger:         logger,
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: time.Second,
	}))
	t.Cleanup(orders.Close)
	ordersURL, err := url.Parse(orders.URL)
	require.NoError(t, err)

	return handler.NewGatewayRouter(handler.GatewayDependencies{
		Catalog: catalogClient,
		Cart:    cartClient,
		Tokens:  tokens,
		Orders:  handler.NewOrdersProxy(ordersURL, logger),
		Pages:   web.Handler(),
		Events:  feed,
		Backends: handler.Pingers{
			grpcclient.NewHealth(connection, catalogv1.CatalogService_ServiceDesc.ServiceName),
			grpcclient.NewHealth(connection, cartv1.CartService_ServiceDesc.ServiceName),
			storage{},
		},
		Logger:         logger,
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: time.Second,
	})
}

func stockOf(t *testing.T, gateway http.Handler, productID int64) int32 {
	t.Helper()

	response := doAs(t, gateway, "", http.MethodGet, "/api/v1/catalog/products", "")
	require.Equal(t, http.StatusOK, response.Code)
	for _, product := range decode[[]productView](t, response) {
		if product.ID == productID {
			return product.Stock
		}
	}
	t.Fatalf("product %d is not in the catalog", productID)
	return 0
}

func TestGateway_Catalog(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t)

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

	gateway := newGateway(t)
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

	gateway := newGateway(t)
	anna := bearer(t, 1, auth.RoleCustomer)
	operator := bearer(t, 100, auth.RoleOperator)

	empty := doAs(t, gateway, anna, http.MethodPost, "/api/v1/orders/checkout", "")
	require.Equal(t, http.StatusBadRequest, empty.Code)
	assert.Equal(t, "EMPTY_CART", decode[handler.ErrorResponse](t, empty).Code)

	require.Equal(t, http.StatusOK, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/1", `{"quantity":4}`).Code)
	require.Equal(t, http.StatusOK, doAs(t, gateway, anna, http.MethodPut, "/api/v1/cart/items/2", `{"quantity":1}`).Code)

	placed := doAs(t, gateway, anna, http.MethodPost, "/api/v1/orders/checkout", "")
	require.Equal(t, http.StatusCreated, placed.Code)
	created := decode[order.Order](t, placed)
	assert.Equal(t, int64(4*8990+12990), created.TotalPrice)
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

	cancelled := doAs(t, gateway, operator, http.MethodPatch, "/api/v1/orders/1/status", `{"status":"cancelled"}`)
	require.Equal(t, http.StatusOK, cancelled.Code)
	assert.EventuallyWithT(t, func(c *assert.CollectT) {
		assert.Equal(c, int32(10), stockOf(t, gateway, 1))
		assert.Equal(c, int32(3), stockOf(t, gateway, 2))
	}, time.Second, 10*time.Millisecond)
}

func TestGateway_ProxiesToOrders(t *testing.T) {
	t.Parallel()

	gateway := newGateway(t)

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
