package memory_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

func newOrder(t *testing.T) order.Order {
	t.Helper()

	created, err := order.New([]order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}}, time.Now().UTC())
	require.NoError(t, err)
	return created
}

func TestOrderRepository_CreateAssignsSequentialIDs(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()

	first, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)
	second, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	assert.Equal(t, int64(1), first.ID)
	assert.Equal(t, int64(2), second.ID)

	orders, err := repository.List(context.Background())
	require.NoError(t, err)
	assert.Equal(t, []order.Order{first, second}, orders)
}

func TestOrderRepository_GetByID(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	created, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	tests := []struct {
		name    string
		id      int64
		wantErr error
	}{
		{name: "existing order", id: created.ID},
		{name: "missing order", id: created.ID + 1, wantErr: order.ErrOrderNotFound},
		{name: "zero id", id: 0, wantErr: order.ErrOrderNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := repository.GetByID(context.Background(), tt.id)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, created, got)
		})
	}
}

func TestOrderRepository_ReturnsCopies(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	created, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	got, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	got.Items[0].Name = "changed"
	got.History[0].Status = order.StatusCancelled

	listed, err := repository.List(context.Background())
	require.NoError(t, err)
	listed[0].Items[0].Price = 1

	stored, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, created, stored)
}

func TestOrderRepository_Update(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	created, err := repository.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	require.NoError(t, created.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
	updated, err := repository.Update(context.Background(), created)
	require.NoError(t, err)
	assert.Equal(t, created, updated)

	stored, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, order.StatusProcessing, stored.Status)
	assert.Len(t, stored.History, 2)

	missing := created
	missing.ID = created.ID + 1
	_, err = repository.Update(context.Background(), missing)
	require.ErrorIs(t, err, order.ErrOrderNotFound)
}

func TestOrderRepository_ConcurrentCreate(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	template := newOrder(t)

	const clients = 50
	var wg sync.WaitGroup
	for i := 0; i < clients; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := repository.Create(context.Background(), template)
			assert.NoError(t, err)
		}()
	}
	wg.Wait()

	orders, err := repository.List(context.Background())
	require.NoError(t, err)
	require.Len(t, orders, clients)

	seen := make(map[int64]bool, clients)
	for _, item := range orders {
		assert.False(t, seen[item.ID])
		seen[item.ID] = true
	}
}
