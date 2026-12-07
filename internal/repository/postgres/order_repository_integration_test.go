//go:build integration

package postgres_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/auth"
	"github.com/masesmirnov/express-orders/internal/handler"
	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/service"
	"github.com/masesmirnov/express-orders/migrations"
)

var (
	pool        *pgxpool.Pool
	catalogPool *pgxpool.Pool
	cartPool    *pgxpool.Pool
	databaseURL string

	customer = order.Actor{UserID: 1}
	operator = order.Actor{UserID: 2, Operator: true}
)

func TestMain(m *testing.M) {
	os.Exit(run(m))
}

func run(m *testing.M) int {
	ctx := context.Background()
	databaseURL = os.Getenv("TEST_DATABASE_URL")

	databases := []struct {
		service string
		env     string
		pool    **pgxpool.Pool
	}{
		{service: migrations.Orders, env: "TEST_DATABASE_URL", pool: &pool},
		{service: migrations.Catalog, env: "TEST_CATALOG_DATABASE_URL", pool: &catalogPool},
		{service: migrations.Cart, env: "TEST_CART_DATABASE_URL", pool: &cartPool},
	}
	for _, database := range databases {
		url := os.Getenv(database.env)
		if url == "" {
			fmt.Fprintln(os.Stderr, database.env, "is required for integration tests")
			return 1
		}
		if err := migrations.Reset(ctx, database.service, url); err != nil {
			fmt.Fprintln(os.Stderr, "reset", database.service, "migrations:", err)
			return 1
		}
		if err := migrations.Up(ctx, database.service, url); err != nil {
			fmt.Fprintln(os.Stderr, "apply", database.service, "migrations:", err)
			return 1
		}

		opened, err := postgres.NewPool(ctx, postgres.PoolConfig{
			DatabaseURL:     url,
			MaxConns:        10,
			MinConns:        1,
			ConnMaxLifetime: time.Minute,
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, "connect to", database.service, "database:", err)
			return 1
		}
		defer opened.Close()
		*database.pool = opened
	}

	return m.Run()
}

func newRepository(t *testing.T) *postgres.OrderRepository {
	t.Helper()

	_, err := pool.Exec(context.Background(), `TRUNCATE users, orders, outbox RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
	_, err = pool.Exec(context.Background(),
		`INSERT INTO users (login, password_hash, role, created_at)
		 VALUES ('anna', 'hash', 'customer', now()), ('operator', 'hash', 'operator', now())`)
	require.NoError(t, err)
	return postgres.NewOrderRepository(pool)
}

func newOrder(t *testing.T) order.Order {
	t.Helper()

	created, err := order.New(1, []order.Item{
		{Name: "Keyboard", Quantity: 2, Price: 500000},
		{Name: "Mouse", Quantity: 1, Price: 150000},
	}, time.Now().UTC().Truncate(time.Microsecond))
	require.NoError(t, err)
	return created
}

func newItems() []order.NewItem {
	return []order.NewItem{
		{Name: "Keyboard", Quantity: 2, Price: 500000},
		{Name: "Mouse", Quantity: 1, Price: 150000},
	}
}

func count(t *testing.T, table string) int {
	t.Helper()

	var rows int
	require.NoError(t, pool.QueryRow(context.Background(), `SELECT count(*) FROM `+table).Scan(&rows))
	return rows
}

func TestCreateAndGetByID(t *testing.T) {
	repository := newRepository(t)
	fresh := newOrder(t)
	fresh.DeliveryPrice = order.DeliveryFee
	fresh.Delivery = order.Delivery{Address: "Садовая улица, 7", Entrance: "2", Floor: "5", Comment: "Домофон не работает"}

	created, err := repository.Create(context.Background(), fresh)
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
	assert.Zero(t, count(t, "outbox"))
}

func TestList(t *testing.T) {
	repository := newRepository(t)
	_, err := pool.Exec(context.Background(),
		`INSERT INTO users (login, password_hash, role, created_at) VALUES ('boris', 'hash', 'customer', now())`)
	require.NoError(t, err)
	const boris = 3
	for i := range 7 {
		next := newOrder(t)
		if i >= 5 {
			next.CustomerID = boris
		}
		created, err := repository.Create(context.Background(), next)
		require.NoError(t, err)
		if slices.Contains([]int64{2, 4, 7}, created.ID) {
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
		{name: "newest first", filter: order.ListFilter{Limit: 2, NewestFirst: true}, wantIDs: []int64{7, 6}},
		{name: "newest first with offset and status", filter: order.ListFilter{Status: order.StatusNew, Limit: 2, Offset: 1, NewestFirst: true}, wantIDs: []int64{5, 3}},
		{name: "second page", filter: order.ListFilter{Limit: 2, Offset: 2}, wantIDs: []int64{3, 4}},
		{name: "offset beyond the end", filter: order.ListFilter{Limit: 2, Offset: 10}, wantIDs: []int64{}},
		{name: "by status", filter: order.ListFilter{Status: order.StatusProcessing, Limit: 10}, wantIDs: []int64{2, 4, 7}},
		{name: "by status with offset", filter: order.ListFilter{Status: order.StatusNew, Limit: 10, Offset: 1}, wantIDs: []int64{3, 5, 6}},
		{name: "customer sees only own orders", filter: order.ListFilter{CustomerID: 1, Limit: 10}, wantIDs: []int64{1, 2, 3, 4, 5}},
		{name: "another customer", filter: order.ListFilter{CustomerID: boris, Limit: 10}, wantIDs: []int64{6, 7}},
		{name: "customer newest first with status", filter: order.ListFilter{CustomerID: 1, Status: order.StatusNew, Limit: 2, NewestFirst: true}, wantIDs: []int64{5, 3}},
		{name: "customer with offset", filter: order.ListFilter{CustomerID: boris, Limit: 10, Offset: 1}, wantIDs: []int64{7}},
		{name: "customer and status of another customer", filter: order.ListFilter{CustomerID: boris, Status: order.StatusProcessing, Limit: 10}, wantIDs: []int64{7}},
		{name: "customer without orders", filter: order.ListFilter{CustomerID: 2, Limit: 10}, wantIDs: []int64{}},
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
				if tt.filter.CustomerID != 0 {
					assert.Equal(t, tt.filter.CustomerID, found.CustomerID)
				}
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
	svc := service.NewOrderService(newRepository(t), nil)
	created, err := svc.Create(context.Background(), customer, order.CreateOrderInput{Items: newItems()})
	require.NoError(t, err)
	_, err = svc.UpdateStatus(context.Background(), operator, created.ID, order.StatusProcessing)
	require.NoError(t, err)

	const clients = 20
	results := make(chan error, clients)
	var wg sync.WaitGroup
	for i := range clients {
		next := order.StatusCompleted
		if i%2 == 1 {
			next = order.StatusCancelled
		}

		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := svc.UpdateStatus(context.Background(), operator, created.ID, next)
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	succeeded := 0
	for err := range results {
		if err == nil {
			succeeded++
			continue
		}
		assert.Truef(t, errors.Is(err, order.ErrInvalidStatusTransition) || errors.Is(err, order.ErrConcurrentUpdate),
			"a losing client must see that the order was changed, got: %v", err)
	}
	assert.Equal(t, 1, succeeded)

	history, err := svc.History(context.Background(), operator, created.ID)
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

func TestUserRepository(t *testing.T) {
	newRepository(t)
	users := postgres.NewUserRepository(pool)
	boris := auth.User{Login: "boris", PasswordHash: "hash", Role: auth.RoleCustomer, CreatedAt: time.Now().UTC().Truncate(time.Microsecond)}

	created, err := users.Create(context.Background(), boris)
	require.NoError(t, err)
	assert.Equal(t, int64(3), created.ID)

	found, err := users.GetByLogin(context.Background(), "boris")
	require.NoError(t, err)
	assert.Equal(t, created, found)

	_, err = users.Create(context.Background(), boris)
	require.ErrorIs(t, err, auth.ErrLoginTaken)

	_, err = users.GetByLogin(context.Background(), "nobody")
	require.ErrorIs(t, err, auth.ErrUserNotFound)
}

func TestAddressRepository(t *testing.T) {
	newRepository(t)
	addresses := postgres.NewAddressRepository(pool)
	const anna, operator = 1, 2

	home, err := addresses.Add(context.Background(), anna, order.Address{Label: "Дом", Line: "Садовая улица, 7", Entrance: "2", Floor: "5"})
	require.NoError(t, err)
	work, err := addresses.Add(context.Background(), anna, order.Address{Line: "Тверская улица, 1"})
	require.NoError(t, err)

	found, err := addresses.Get(context.Background(), anna, home.ID)
	require.NoError(t, err)
	assert.Equal(t, home, found)
	_, err = addresses.Get(context.Background(), operator, home.ID)
	require.ErrorIs(t, err, order.ErrAddressNotFound)

	listed, err := addresses.List(context.Background(), anna)
	require.NoError(t, err)
	assert.Equal(t, []order.Address{home, work}, listed)
	listed, err = addresses.List(context.Background(), operator)
	require.NoError(t, err)
	assert.Empty(t, listed)

	require.ErrorIs(t, addresses.Delete(context.Background(), operator, home.ID), order.ErrAddressNotFound)
	require.NoError(t, addresses.Delete(context.Background(), anna, home.ID))
	require.ErrorIs(t, addresses.Delete(context.Background(), anna, home.ID), order.ErrAddressNotFound)

	for range order.MaxAddresses - 1 {
		_, err = addresses.Add(context.Background(), anna, order.Address{Line: "Тверская улица, 1"})
		require.NoError(t, err)
	}
	_, err = addresses.Add(context.Background(), anna, order.Address{Line: "Тверская улица, 1"})
	require.ErrorIs(t, err, order.ErrTooManyAddresses)
}

func TestAPI_OrderLifecycle(t *testing.T) {
	orders := newRepository(t)
	tokens, err := auth.NewTokenManager("test-secret-that-is-long-enough-32b", time.Hour)
	require.NoError(t, err)
	authService := auth.NewService(postgres.NewUserRepository(pool), tokens)
	require.NoError(t, authService.EnsureOperator(context.Background(), auth.Credentials{Login: "chief", Password: "chief-password"}))

	router := handler.NewRouter(handler.Dependencies{
		Orders:         service.NewOrderService(orders, nil),
		Auth:           authService,
		Tokens:         tokens,
		Storage:        pool,
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
		Metrics:        prometheus.NewRegistry(),
		RequestTimeout: 5 * time.Second,
	})

	call := func(token, method, path, body string) *httptest.ResponseRecorder {
		request := httptest.NewRequest(method, path, strings.NewReader(body))
		if token != "" {
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response := httptest.NewRecorder()
		router.ServeHTTP(response, request)
		return response
	}
	login := func(credentials string) string {
		response := call("", http.MethodPost, "/api/v1/auth/login", credentials)
		require.Equal(t, http.StatusOK, response.Code)
		var token auth.Token
		require.NoError(t, json.NewDecoder(response.Body).Decode(&token))
		return token.AccessToken
	}

	require.Equal(t, http.StatusOK, call("", http.MethodGet, "/ready", "").Code)
	require.Equal(t, http.StatusUnauthorized, call("", http.MethodGet, "/api/v1/orders", "").Code)

	buyer := `{"login":"buyer","password":"buyer-password"}`
	require.Equal(t, http.StatusCreated, call("", http.MethodPost, "/api/v1/auth/register", buyer).Code)
	require.Equal(t, http.StatusConflict, call("", http.MethodPost, "/api/v1/auth/register", buyer).Code)
	buyerToken := login(buyer)
	chiefToken := login(`{"login":"chief","password":"chief-password"}`)

	created := call(buyerToken, http.MethodPost, "/api/v1/orders", `{"items":[{"name":"Keyboard","quantity":2,"price":500000}]}`)
	require.Equal(t, http.StatusCreated, created.Code)
	var saved order.Order
	require.NoError(t, json.NewDecoder(created.Body).Decode(&saved))
	assert.Equal(t, int64(1000000), saved.TotalPrice)

	path := fmt.Sprintf("/api/v1/orders/%d", saved.ID)
	require.Equal(t, http.StatusOK, call(buyerToken, http.MethodGet, path, "").Code)
	require.Equal(t, http.StatusForbidden, call(buyerToken, http.MethodPatch, path+"/status", `{"status":"processing"}`).Code)
	require.Equal(t, http.StatusOK, call(chiefToken, http.MethodPatch, path+"/status", `{"status":"processing"}`).Code)
	require.Equal(t, http.StatusOK, call(chiefToken, http.MethodPatch, path+"/status", `{"status":"completed"}`).Code)
	require.Equal(t, http.StatusConflict, call(chiefToken, http.MethodPatch, path+"/status", `{"status":"cancelled"}`).Code)
	require.Equal(t, http.StatusNotFound, call(chiefToken, http.MethodGet, "/api/v1/orders/999", "").Code)

	history := call(buyerToken, http.MethodGet, path+"/history", "")
	require.Equal(t, http.StatusOK, history.Code)
	var changes []order.StatusChange
	require.NoError(t, json.NewDecoder(history.Body).Decode(&changes))
	require.Len(t, changes, 3)
	assert.Equal(t, order.StatusCompleted, changes[2].Status)

	list := call(buyerToken, http.MethodGet, "/api/v1/orders?status=completed", "")
	require.Equal(t, http.StatusOK, list.Code)
	var found []order.Order
	require.NoError(t, json.NewDecoder(list.Body).Decode(&found))
	require.Len(t, found, 1)
	assert.Equal(t, saved.ID, found[0].ID)
}

func TestMigrations_DownAndUpAgain(t *testing.T) {
	ctx := context.Background()
	databases := []struct {
		service string
		env     string
		table   string
		pool    **pgxpool.Pool
	}{
		{service: migrations.Orders, env: "TEST_DATABASE_URL", table: "orders", pool: &pool},
		{service: migrations.Catalog, env: "TEST_CATALOG_DATABASE_URL", table: "products", pool: &catalogPool},
		{service: migrations.Cart, env: "TEST_CART_DATABASE_URL", table: "cart_items", pool: &cartPool},
	}

	for _, database := range databases {
		t.Run(database.service, func(t *testing.T) {
			url := os.Getenv(database.env)
			exists := func() bool {
				var found bool
				require.NoError(t, (*database.pool).QueryRow(ctx, `SELECT to_regclass($1) IS NOT NULL`, database.table).Scan(&found))
				return found
			}

			require.NoError(t, migrations.Reset(ctx, database.service, url))
			assert.False(t, exists())

			require.NoError(t, migrations.Up(ctx, database.service, url))
			require.NoError(t, migrations.Up(ctx, database.service, url))
			assert.True(t, exists())
		})
	}
}

func TestMigrations_ConcurrentUpIsSafe(t *testing.T) {
	ctx := context.Background()
	require.NoError(t, migrations.Reset(ctx, migrations.Orders, databaseURL))

	const copies = 4
	results := make(chan error, copies)
	for range copies {
		go func() {
			results <- migrations.Up(ctx, migrations.Orders, databaseURL)
		}()
	}
	for range copies {
		require.NoError(t, <-results)
	}

	lines, err := migrations.Status(ctx, migrations.Orders, databaseURL)
	require.NoError(t, err)
	require.NotEmpty(t, lines)
	for _, line := range lines {
		assert.True(t, strings.HasPrefix(line, "applied"), line)
	}
}

func TestCreate_IdempotencyKey(t *testing.T) {
	repository := newRepository(t)
	ctx := context.Background()

	first := newOrder(t)
	first.IdempotencyKey = "retry-1"
	created, err := repository.Create(ctx, first)
	require.NoError(t, err)

	_, err = repository.Create(ctx, first)
	require.ErrorIs(t, err, order.ErrDuplicateRequest)
	assert.Equal(t, 1, count(t, "orders"))
	assert.Equal(t, 2, count(t, "order_items"))

	found, err := repository.GetByIdempotencyKey(ctx, created.CustomerID, "retry-1")
	require.NoError(t, err)
	assert.Equal(t, created, found)

	_, err = repository.GetByIdempotencyKey(ctx, created.CustomerID, "unknown")
	require.ErrorIs(t, err, order.ErrOrderNotFound)

	svc := service.NewOrderService(repository, nil)
	const retries = 20
	ids := make(chan int64, retries)
	var wg sync.WaitGroup
	for range retries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			saved, err := svc.Create(ctx, customer, order.CreateOrderInput{Items: newItems(), IdempotencyKey: "double-click"})
			assert.NoError(t, err)
			ids <- saved.ID
		}()
	}
	wg.Wait()
	close(ids)

	winner := <-ids
	for id := range ids {
		assert.Equal(t, winner, id)
	}
	assert.Equal(t, 2, count(t, "orders"))
}
