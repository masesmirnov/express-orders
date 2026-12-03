package grpcserver_test

import (
	"context"
	"io"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	healthv1 "google.golang.org/grpc/health/grpc_health_v1"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	cartv1 "github.com/masesmirnov/express-orders/internal/gen/cart/v1"
	catalogv1 "github.com/masesmirnov/express-orders/internal/gen/catalog/v1"
	"github.com/masesmirnov/express-orders/internal/grpcserver"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

func dial(t *testing.T) *grpc.ClientConn {
	t.Helper()

	return dialWithMetrics(t, prometheus.NewRegistry())
}

func dialWithMetrics(t *testing.T, registry *prometheus.Registry) *grpc.ClientConn {
	t.Helper()

	server := grpcserver.New(slog.New(slog.NewJSONHandler(io.Discard, nil)), registry)
	products := memory.NewProductRepository(
		catalog.Product{ID: 1, Name: "Молоко 3,2%", Price: 8990, Stock: 5},
		catalog.Product{ID: 2, Name: "Хлеб бородинский", Price: 5490, Stock: 0},
	)
	catalogv1.RegisterCatalogServiceServer(server, grpcserver.NewCatalogServer(catalog.NewService(products)))
	cartv1.RegisterCartServiceServer(server, grpcserver.NewCartServer(cart.NewService(memory.NewCartRepository())))
	grpcserver.EnableHealth(server)

	listener := bufconn.Listen(1 << 20)
	go func() { _ = server.Serve(listener) }()
	t.Cleanup(server.Stop)

	connection, err := grpc.NewClient("passthrough:///bufnet",
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
		grpc.WithTransportCredentials(insecure.NewCredentials()),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = connection.Close() })
	return connection
}

func TestCatalogServer(t *testing.T) {
	t.Parallel()

	client := catalogv1.NewCatalogServiceClient(dial(t))
	ctx := context.Background()

	listed, err := client.ListProducts(ctx, &catalogv1.ListProductsRequest{})
	require.NoError(t, err)
	require.Len(t, listed.GetProducts(), 2)
	assert.Equal(t, "Молоко 3,2%", listed.GetProducts()[0].GetName())

	reservation := &catalogv1.ReserveStockRequest{
		ReservationId: uuid.NewString(),
		Items:         []*catalogv1.StockItem{{ProductId: 1, Quantity: 2}},
	}
	reserved, err := client.ReserveStock(ctx, reservation)
	require.NoError(t, err)
	require.Len(t, reserved.GetItems(), 1)
	assert.Equal(t, int64(8990), reserved.GetItems()[0].GetPrice())

	_, err = client.ReserveStock(ctx, reservation)
	require.NoError(t, err)

	found, err := client.GetProducts(ctx, &catalogv1.GetProductsRequest{Ids: []int64{1, 99}})
	require.NoError(t, err)
	require.Len(t, found.GetProducts(), 1)
	assert.Equal(t, int32(3), found.GetProducts()[0].GetStock())

	_, err = client.ReleaseStock(ctx, &catalogv1.ReleaseStockRequest{ReservationId: reservation.GetReservationId()})
	require.NoError(t, err)

	_, err = client.ReserveStock(ctx, reservation)
	assert.Equal(t, codes.Aborted, status.Code(err))

	_, err = client.ReleaseStock(ctx, &catalogv1.ReleaseStockRequest{ReservationId: "not-a-uuid"})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestCatalogServer_ErrorCodes(t *testing.T) {
	t.Parallel()

	client := catalogv1.NewCatalogServiceClient(dial(t))

	tests := []struct {
		name  string
		items []*catalogv1.StockItem
		want  codes.Code
	}{
		{name: "no items", items: nil, want: codes.InvalidArgument},
		{name: "zero quantity", items: []*catalogv1.StockItem{{ProductId: 1, Quantity: 0}}, want: codes.InvalidArgument},
		{name: "unknown product", items: []*catalogv1.StockItem{{ProductId: 99, Quantity: 1}}, want: codes.NotFound},
		{name: "not enough stock", items: []*catalogv1.StockItem{{ProductId: 2, Quantity: 1}}, want: codes.FailedPrecondition},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			_, err := client.ReserveStock(context.Background(), &catalogv1.ReserveStockRequest{
				ReservationId: uuid.NewString(),
				Items:         tt.items,
			})

			assert.Equal(t, tt.want, status.Code(err))
		})
	}

	_, err := client.ListProducts(context.Background(), &catalogv1.ListProductsRequest{Limit: -1})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))
}

func TestMetrics_CountCallsByMethodAndCode(t *testing.T) {
	t.Parallel()

	registry := prometheus.NewRegistry()
	client := catalogv1.NewCatalogServiceClient(dialWithMetrics(t, registry))
	ctx := context.Background()

	_, err := client.ListProducts(ctx, &catalogv1.ListProductsRequest{})
	require.NoError(t, err)
	_, err = client.ListProducts(ctx, &catalogv1.ListProductsRequest{})
	require.NoError(t, err)
	_, err = client.ListProducts(ctx, &catalogv1.ListProductsRequest{Limit: -1})
	require.Error(t, err)

	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
		# HELP grpc_server_handled_total gRPC calls by method and status code.
		# TYPE grpc_server_handled_total counter
		grpc_server_handled_total{code="InvalidArgument",method="/catalog.v1.CatalogService/ListProducts"} 1
		grpc_server_handled_total{code="OK",method="/catalog.v1.CatalogService/ListProducts"} 2
	`), "grpc_server_handled_total"))
}

func TestCartServer(t *testing.T) {
	t.Parallel()

	client := cartv1.NewCartServiceClient(dial(t))
	ctx := context.Background()

	changed, err := client.SetItem(ctx, &cartv1.SetItemRequest{UserId: 7, ProductId: 1, Quantity: 2})
	require.NoError(t, err)
	require.Len(t, changed.GetItems(), 1)

	got, err := client.GetCart(ctx, &cartv1.GetCartRequest{UserId: 7})
	require.NoError(t, err)
	require.Len(t, got.GetItems(), 1)
	assert.Equal(t, int32(2), got.GetItems()[0].GetQuantity())

	_, err = client.SetItem(ctx, &cartv1.SetItemRequest{UserId: 7, ProductId: 1, Quantity: 100})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	read, err := client.SetItem(ctx, &cartv1.SetItemRequest{UserId: 7, ProductId: 3, Quantity: 1})
	require.NoError(t, err)
	require.Len(t, read.GetItems(), 2)
	_, err = client.SetItem(ctx, &cartv1.SetItemRequest{UserId: 7, ProductId: 3, Quantity: 1})
	require.NoError(t, err)
	_, err = client.RemoveItems(ctx, &cartv1.RemoveItemsRequest{UserId: 7, Items: read.GetItems()})
	require.NoError(t, err)
	left, err := client.GetCart(ctx, &cartv1.GetCartRequest{UserId: 7})
	require.NoError(t, err)
	require.Len(t, left.GetItems(), 1)
	assert.Equal(t, int64(3), left.GetItems()[0].GetProductId())

	_, err = client.RemoveItems(ctx, &cartv1.RemoveItemsRequest{UserId: 0})
	assert.Equal(t, codes.InvalidArgument, status.Code(err))

	_, err = client.Clear(ctx, &cartv1.ClearRequest{UserId: 7})
	require.NoError(t, err)

	empty, err := client.GetCart(ctx, &cartv1.GetCartRequest{UserId: 7})
	require.NoError(t, err)
	assert.Empty(t, empty.GetItems())
}

func TestHealth(t *testing.T) {
	t.Parallel()

	client := healthv1.NewHealthClient(dial(t))

	for _, service := range []string{"", "catalog.v1.CatalogService", "cart.v1.CartService"} {
		response, err := client.Check(context.Background(), &healthv1.HealthCheckRequest{Service: service})
		require.NoError(t, err)
		assert.Equal(t, healthv1.HealthCheckResponse_SERVING, response.GetStatus(), service)
	}

	_, err := client.Check(context.Background(), &healthv1.HealthCheckRequest{Service: "orders.v1.OrderService"})
	assert.Equal(t, codes.NotFound, status.Code(err))
}
