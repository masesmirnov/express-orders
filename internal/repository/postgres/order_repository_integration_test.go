//go:build integration

package postgres_test

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/service"
	"github.com/masesmirnov/express-orders/migrations"
)

var (
	pool        *pgxpool.Pool
	databaseURL string
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	databaseURL = os.Getenv("TEST_DATABASE_URL")
	if databaseURL == "" {
		fmt.Fprintln(os.Stderr, "TEST_DATABASE_URL is required for integration tests")
		return 1
	}

	ctx := context.Background()
	if err := migrations.Reset(ctx, databaseURL); err != nil {
		fmt.Fprintln(os.Stderr, "reset migrations:", err)
		return 1
	}
	if err := migrations.Up(ctx, databaseURL); err != nil {
		fmt.Fprintln(os.Stderr, "apply migrations:", err)
		return 1
	}

	var err error
	pool, err = postgres.NewPool(ctx, postgres.PoolConfig{
		DatabaseURL:     databaseURL,
		MaxConns:        10,
		MinConns:        1,
		ConnMaxLifetime: time.Minute,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "connect:", err)
		return 1
	}
	defer pool.Close()

	return m.Run()
}

func newRepository(t *testing.T) *postgres.OrderRepository {
	t.Helper()

	_, err := pool.Exec(context.Background(), `TRUNCATE orders RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
	return postgres.NewOrderRepository(pool)
}

func newOrder(t *testing.T) order.Order {
	t.Helper()

	created, err := order.New([]order.Item{
		{Name: "Keyboard", Quantity: 2, Price: 500000},
		{Name: "Mouse", Quantity: 1, Price: 150000},
	}, time.Now().UTC().Truncate(time.Microsecond))
	require.NoError(t, err)
	return created
}

func count(t *testing.T, table string) int {
	t.Helper()

	var rows int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&rows))
	return rows
}

func TestCreateAndGetByID(t *testing.T) {
	repository := newRepository(t)

	created, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)
	assert.Equal(t, int64(1), created.ID)

	found, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, found)
}

func TestGetByID_NotFound(t *testing.T) {
	repository := newRepository(t)

	_, err := repository.GetByID(context.Background(), 42)

	require.ErrorIs(t, err, order.ErrOrderNotFound)
}

func TestCreate_SavesNothingWhenItemIsRejected(t *testing.T) {
	repository := newRepository(t)
	broken := newOrder(t)
	broken.Items[1].Quantity = 0

	_, err := repository.Create(context.Background(), broken)

	require.Error(t, err)
	assert.Zero(t, count(t, "orders"))
	assert.Zero(t, count(t, "order_items"))
	assert.Zero(t, count(t, "order_status_history"))
}

func TestList(t *testing.T) {
	repository := newRepository(t)
	for i := 0; i < 5; i++ {
		created, err := repository.Create(context.Background(), newOrder(t))
		require.NoError(t, err)
		if i%2 == 1 {
			require.NoError(t, created.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
			_, err = repository.Update(context.Background(), created)
			require.NoError(t, err)
		}
	}

	tests := []struct {
		name    string
		filter  order.ListFilter
		wantIDs []int64
	}{
		{name: "first page", filter: order.ListFilter{Limit: 2}, wantIDs: []int64{1, 2}},
		{name: "second page", filter: order.ListFilter{Limit: 2, Offset: 2}, wantIDs: []int64{3, 4}},
		{name: "offset beyond the end", filter: order.ListFilter{Limit: 2, Offset: 10}, wantIDs: []int64{}},
		{name: "by status", filter: order.ListFilter{Status: order.StatusProcessing, Limit: 10}, wantIDs: []int64{2, 4}},
		{name: "by status with offset", filter: order.ListFilter{Status: order.StatusNew, Limit: 10, Offset: 1}, wantIDs: []int64{3, 5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			orders, err := repository.List(context.Background(), tt.filter)

			require.NoError(t, err)
			ids := make([]int64, 0, len(orders))
			for _, found := range orders {
				ids = append(ids, found.ID)
				assert.Len(t, found.Items, 2)
				assert.Equal(t, int64(1150000), found.TotalPrice)
				assert.Nil(t, found.History)
			}
			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestUpdate(t *testing.T) {
	repository := newRepository(t)
	created, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	changed := created
	require.NoError(t, changed.ChangeStatus(order.StatusProcessing, time.Now().UTC().Truncate(time.Microsecond)))
	updated, err := repository.Update(context.Background(), changed)
	require.NoError(t, err)
	assert.Equal(t, created.Version+1, updated.Version)

	stored, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, updated, stored)

	t.Run("stale version is rejected and writes nothing", func(t *testing.T) {
		stale := created
		require.NoError(t, stale.ChangeStatus(order.StatusCancelled, time.Now().UTC()))

		_, err := repository.Update(context.Background(), stale)

		require.ErrorIs(t, err, order.ErrConcurrentUpdate)
		assert.Equal(t, 2, count(t, "order_status_history"))
	})

	t.Run("missing order", func(t *testing.T) {
		missing := updated
		missing.ID = 42

		_, err := repository.Update(context.Background(), missing)

		require.ErrorIs(t, err, order.ErrOrderNotFound)
	})
}

func TestUpdateStatus_ConcurrentClients(t *testing.T) {
	svc := service.NewOrderService(newRepository(t))
	created, err := svc.Create(context.Background(), order.CreateOrderInput{Items: newOrder(t).Items})
	require.NoError(t, err)
	_, err = svc.UpdateStatus(context.Background(), created.ID, order.StatusProcessing)
	require.NoError(t, err)

	const clients = 20
	results := make(chan error, clients)
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		next := order.StatusCompleted
		if i%2 == 1 {
			next = order.StatusCancelled
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.UpdateStatus(context.Background(), created.ID, next)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
		}
	}
	assert.Equal(t, 1, succeeded)

	history, err := svc.History(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Len(t, history, 3)
}

func TestCancelledContextStopsQuery(t *testing.T) {
	repository := newRepository(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	_, err := repository.Create(ctx, newOrder(t))

	require.ErrorIs(t, err, context.Canceled)
	assert.Zero(t, count(t, "orders"))
}

func TestAPI_OrderLifecycle(t *testing.T) {
	logger := slog.New(slog.NewJSONHandler(io.Discard, nil))
	router := handler.NewRouter(service.NewOrderService(newRepository(t)), pool, logger, 5*time.Second)

	call := func(method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}

	ready := call(http.MethodGet, "/ready", "")
	require.Equal(t, http.StatusOK, ready.Code)

	created := call(http.MethodPost, "/api/v1/orders", `{"items":[{"name":"Keyboard","quantity":2,"price":500000}]}`)
	require.Equal(t, http.StatusCreated, created.Code)
	var saved order.Order
	require.NoError(t, json.NewDecoder(created.Body).Decode(&saved))
	assert.Equal(t, int64(1000000), saved.TotalPrice)

	path := fmt.Sprintf("/api/v1/orders/%d", saved.ID)
	require.Equal(t, http.StatusOK, call(http.MethodGet, path, "").Code)
	require.Equal(t, http.StatusOK, call(http.MethodPatch, path+"/status", `{"status":"processing"}`).Code)
	require.Equal(t, http.StatusOK, call(http.MethodPatch, path+"/status", `{"status":"completed"}`).Code)
	require.Equal(t, http.StatusConflict, call(http.MethodPatch, path+"/status", `{"status":"cancelled"}`).Code)
	require.Equal(t, http.StatusNotFound, call(http.MethodGet, "/api/v1/orders/999", "").Code)

	history := call(http.MethodGet, path+"/history", "")
	require.Equal(t, http.StatusOK, history.Code)
	var changes []order.StatusChange
	require.NoError(t, json.NewDecoder(history.Body).Decode(&changes))
	require.Len(t, changes, 3)
	assert.Equal(t, order.StatusCompleted, changes[2].Status)

	list := call(http.MethodGet, "/api/v1/orders?status=completed", "")
	require.Equal(t, http.StatusOK, list.Code)
	var orders []order.Order
	require.NoError(t, json.NewDecoder(list.Body).Decode(&orders))
	require.Len(t, orders, 1)
	assert.Equal(t, saved.ID, orders[0].ID)
}

func TestMigrations_DownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	exists := func() bool {
		var found bool
		require.NoError(t, pool.QueryRow(ctx, `SELECT to_regclass('orders') IS NOT NULL`).Scan(&found))
		return found
	}

	require.NoError(t, migrations.Reset(ctx, databaseURL))
	assert.False(t, exists())

	require.NoError(t, migrations.Up(ctx, databaseURL))
	require.NoError(t, migrations.Up(ctx, databaseURL))
	assert.True(t, exists())
}
