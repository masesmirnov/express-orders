//go:build integration

package postgres_test

import (
	"context"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
)

func newProductRepository(t *testing.T) *postgres.ProductRepository {
	t.Helper()

	_, err := catalogPool.Exec(context.Background(), `TRUNCATE products, reservations RESTART IDENTITY CASCADE`)
	require.NoError(t, err)
	_, err = catalogPool.Exec(context.Background(),
		`INSERT INTO products (name, price, stock)
		 VALUES ('Молоко 3,2%', 8990, 10), ('Хлеб бородинский', 5490, 3), ('Сыр российский', 21990, 0)`)
	require.NoError(t, err)
	return postgres.NewProductRepository(catalogPool)
}

func stockOf(t *testing.T, repository *postgres.ProductRepository, id int64) int32 {
	t.Helper()

	products, err := repository.GetByIDs(context.Background(), []int64{id})
	require.NoError(t, err)
	require.Len(t, products, 1)
	return products[0].Stock
}

func TestProductRepository_ListAndGet(t *testing.T) {
	repository := newProductRepository(t)

	page, err := repository.List(context.Background(), 2, 1)
	require.NoError(t, err)
	require.Len(t, page, 2)
	assert.Equal(t, catalog.Product{ID: 2, Name: "Хлеб бородинский", Price: 5490, Stock: 3}, page[0])

	found, err := repository.GetByIDs(context.Background(), []int64{3, 1, 99})
	require.NoError(t, err)
	require.Len(t, found, 2)
	assert.Equal(t, int64(1), found[0].ID)
	assert.Equal(t, int64(3), found[1].ID)
}

func TestProductRepository_Reserve(t *testing.T) {
	tests := []struct {
		name      string
		items     []catalog.StockItem
		wantErr   error
		wantStock map[int64]int32
	}{
		{
			name:      "takes every item out of stock",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 4}, {ProductID: 2, Quantity: 3}},
			wantStock: map[int64]int32{1: 6, 2: 0},
		},
		{
			name:      "takes nothing when the second item is short",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 4}, {ProductID: 2, Quantity: 4}},
			wantErr:   catalog.ErrOutOfStock,
			wantStock: map[int64]int32{1: 10, 2: 3},
		},
		{
			name:      "takes nothing when a product is unknown",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 1}, {ProductID: 99, Quantity: 1}},
			wantErr:   catalog.ErrProductNotFound,
			wantStock: map[int64]int32{1: 10},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repository := newProductRepository(t)

			reservationID := uuid.NewString()

			reserved, err := repository.Reserve(context.Background(), reservationID, tt.items)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				require.Len(t, reserved, len(tt.items))
				assert.Equal(t, catalog.ReservedItem{ProductID: 1, Name: "Молоко 3,2%", Price: 8990, Quantity: 4}, reserved[0])
			}
			for id, want := range tt.wantStock {
				assert.Equal(t, want, stockOf(t, repository, id))
			}
			var reservations int
			require.NoError(t, catalogPool.QueryRow(context.Background(),
				`SELECT count(*) FROM reservations WHERE id = $1`, reservationID).Scan(&reservations))
			assert.Equal(t, tt.wantErr == nil, reservations == 1)
		})
	}
}

func TestProductRepository_ReserveAndRelease_AreIdempotent(t *testing.T) {
	repository := newProductRepository(t)
	ctx := context.Background()
	reservationID := uuid.NewString()
	items := []catalog.StockItem{{ProductID: 1, Quantity: 4}, {ProductID: 2, Quantity: 1}}

	first, err := repository.Reserve(ctx, reservationID, items)
	require.NoError(t, err)
	second, err := repository.Reserve(ctx, reservationID, items)
	require.NoError(t, err)
	assert.Equal(t, first, second)
	assert.Equal(t, int32(6), stockOf(t, repository, 1))
	assert.Equal(t, int32(2), stockOf(t, repository, 2))

	require.NoError(t, repository.Release(ctx, reservationID))
	require.NoError(t, repository.Release(ctx, reservationID))
	assert.Equal(t, int32(10), stockOf(t, repository, 1))
	assert.Equal(t, int32(3), stockOf(t, repository, 2))

	_, err = repository.Reserve(ctx, reservationID, items)
	require.ErrorIs(t, err, catalog.ErrReservationReleased)
	assert.Equal(t, int32(10), stockOf(t, repository, 1))
}

func TestProductRepository_ReleaseBeforeReserveBlocksIt(t *testing.T) {
	repository := newProductRepository(t)
	reservationID := uuid.NewString()

	require.NoError(t, repository.Release(context.Background(), reservationID))
	_, err := repository.Reserve(context.Background(), reservationID, []catalog.StockItem{{ProductID: 1, Quantity: 1}})

	require.ErrorIs(t, err, catalog.ErrReservationReleased)
	assert.Equal(t, int32(10), stockOf(t, repository, 1))
}

func TestProductRepository_ConcurrentRepeatsTakeStockOnce(t *testing.T) {
	repository := newProductRepository(t)
	reservationID := uuid.NewString()

	const repeats = 20
	var wg sync.WaitGroup
	for range repeats {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repository.Reserve(context.Background(), reservationID, []catalog.StockItem{{ProductID: 1, Quantity: 3}})
			assert.NoError(t, err)
		}()
	}
	wg.Wait()

	assert.Equal(t, int32(7), stockOf(t, repository, 1))
}

func TestProductRepository_ReserveRacingWithReleaseKeepsStock(t *testing.T) {
	repository := newProductRepository(t)
	items := []catalog.StockItem{{ProductID: 1, Quantity: 1}, {ProductID: 2, Quantity: 1}}

	outcomes := map[bool]int{}
	for range 100 {
		reservationID := uuid.NewString()
		var reserved bool
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, err := repository.Reserve(context.Background(), reservationID, items)
			if err != nil {
				assert.ErrorIs(t, err, catalog.ErrReservationReleased)
			}
			reserved = err == nil
		}()
		go func() {
			defer wg.Done()
			<-start
			assert.NoError(t, repository.Release(context.Background(), reservationID))
		}()
		close(start)
		wg.Wait()
		outcomes[reserved]++
	}

	assert.Positive(t, outcomes[true], "the reserve never won the race")
	assert.Positive(t, outcomes[false], "the release never won the race")
	assert.Equal(t, int32(10), stockOf(t, repository, 1))
	assert.Equal(t, int32(3), stockOf(t, repository, 2))
}

func TestProductRepository_ConcurrentBuyersNeverOversell(t *testing.T) {
	service := catalog.NewService(newProductRepository(t))

	const buyers = 30
	results := make(chan error, buyers)
	var wg sync.WaitGroup
	for range buyers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := service.Reserve(context.Background(), uuid.NewString(), []catalog.StockItem{{ProductID: 1, Quantity: 1}})
			results <- err
		}()
	}
	wg.Wait()
	close(results)

	sold := 0
	for err := range results {
		if err == nil {
			sold++
			continue
		}
		assert.ErrorIs(t, err, catalog.ErrOutOfStock)
	}
	assert.Equal(t, 10, sold)

	var stock int32
	require.NoError(t, catalogPool.QueryRow(context.Background(), `SELECT stock FROM products WHERE id = 1`).Scan(&stock))
	assert.Zero(t, stock)
}

func withoutTime(items []cart.Item) []cart.Item {
	plain := make([]cart.Item, 0, len(items))
	for _, item := range items {
		plain = append(plain, cart.Item{ProductID: item.ProductID, Quantity: item.Quantity})
	}
	return plain
}

func TestCartRepository_RemoveItems(t *testing.T) {
	_, err := cartPool.Exec(context.Background(), `TRUNCATE cart_items`)
	require.NoError(t, err)
	repository := postgres.NewCartRepository(cartPool)
	ctx := context.Background()
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 5, Quantity: 1}))
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 7, Quantity: 4}))
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 8, Quantity: 2}))
	require.NoError(t, repository.Set(ctx, 2, cart.Item{ProductID: 5, Quantity: 1}))
	read, err := repository.Get(ctx, 1)
	require.NoError(t, err)
	require.Len(t, read, 3)
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 7, Quantity: 4}))
	bought := []cart.Item{read[0], read[1], {ProductID: 404, Quantity: 1, UpdatedAt: read[2].UpdatedAt}}

	require.NoError(t, repository.RemoveItems(ctx, 1, bought))
	require.NoError(t, repository.RemoveItems(ctx, 1, bought))
	require.NoError(t, repository.RemoveItems(ctx, 1, nil))

	items, err := repository.Get(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 7, Quantity: 4}, {ProductID: 8, Quantity: 2}}, withoutTime(items),
		"a row put again after it was read is another row and stays")
	other, err := repository.Get(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 5, Quantity: 1}}, withoutTime(other))
}

func TestCartRepository(t *testing.T) {
	_, err := cartPool.Exec(context.Background(), `TRUNCATE cart_items`)
	require.NoError(t, err)
	repository := postgres.NewCartRepository(cartPool)
	ctx := context.Background()

	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 7, Quantity: 2}))
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 5, Quantity: 1}))
	require.NoError(t, repository.Set(ctx, 1, cart.Item{ProductID: 7, Quantity: 4}))
	require.NoError(t, repository.Set(ctx, 2, cart.Item{ProductID: 7, Quantity: 9}))

	items, err := repository.Get(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 5, Quantity: 1}, {ProductID: 7, Quantity: 4}}, withoutTime(items))

	require.NoError(t, repository.Remove(ctx, 1, 5))
	require.NoError(t, repository.Remove(ctx, 1, 404))
	items, err = repository.Get(ctx, 1)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 7, Quantity: 4}}, withoutTime(items))

	require.NoError(t, repository.Clear(ctx, 1))
	items, err = repository.Get(ctx, 1)
	require.NoError(t, err)
	assert.Empty(t, items)

	other, err := repository.Get(ctx, 2)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 7, Quantity: 9}}, withoutTime(other))

	require.Error(t, repository.Set(ctx, 1, cart.Item{ProductID: 7, Quantity: 0}))
}
