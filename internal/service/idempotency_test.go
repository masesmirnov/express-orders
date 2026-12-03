package service_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
)

func inputWithKey(key string) order.CreateOrderInput {
	return order.CreateOrderInput{Items: []order.Item{keyboard()}, IdempotencyKey: key}
}

func TestOrderService_Create_IdempotencyKey(t *testing.T) {
	t.Parallel()

	stranger := order.Actor{UserID: 2}

	tests := []struct {
		name       string
		firstKey   string
		secondKey  string
		second     order.Actor
		wantOrders int
	}{
		{name: "repeat with the same key returns the same order", firstKey: "retry-1", secondKey: "retry-1", second: customer, wantOrders: 1},
		{name: "another key creates another order", firstKey: "retry-1", secondKey: "retry-2", second: customer, wantOrders: 2},
		{name: "without a key every request creates an order", second: customer, wantOrders: 2},
		{name: "keys of different customers do not collide", firstKey: "retry-1", secondKey: "retry-1", second: stranger, wantOrders: 2},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repository := &fakeRepository{}
			svc := service.NewOrderService(repository, nil)

			first, err := svc.Create(context.Background(), customer, inputWithKey(tt.firstKey))
			require.NoError(t, err)
			second, err := svc.Create(context.Background(), tt.second, inputWithKey(tt.secondKey))
			require.NoError(t, err)

			assert.Len(t, repository.orders, tt.wantOrders)
			assert.Equal(t, tt.wantOrders == 1, first.ID == second.ID)
		})
	}

	t.Run("key is too long", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.Create(context.Background(), customer, inputWithKey(strings.Repeat("k", order.MaxIdempotencyKeyLength+1)))

		require.ErrorIs(t, err, order.ErrInvalidIdempotencyKey)
	})
}

func TestOrderService_Create_ConcurrentRetriesMakeOneOrder(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	svc := service.NewOrderService(repository, nil)

	const retries = 20
	ids := make(chan int64, retries)
	var wg sync.WaitGroup
	for range retries {
		wg.Add(1)
		go func() {
			defer wg.Done()
			created, err := svc.Create(context.Background(), customer, inputWithKey("double-click"))
			assert.NoError(t, err)
			ids <- created.ID
		}()
	}
	wg.Wait()
	close(ids)

	for id := range ids {
		assert.Equal(t, int64(1), id)
	}
	orders, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Len(t, orders, 1)
}

func TestOrderService_Checkout_IdempotencyKey(t *testing.T) {
	t.Parallel()

	inCart := []order.CartItem{cartRow(1, 2, 0)}

	t.Run("repeat does not reserve stock again", func(t *testing.T) {
		t.Parallel()

		repository, stock := &fakeRepository{}, &fakeStock{}
		svc := newCheckout(repository, &fakeCart{items: inCart}, stock)

		first, err := svc.Checkout(context.Background(), customer, "pay-button")
		require.NoError(t, err)
		second, err := svc.Checkout(context.Background(), customer, "pay-button")
		require.NoError(t, err)

		assert.Equal(t, first.ID, second.ID)
		assert.Len(t, repository.orders, 1)
		assert.Len(t, stock.reservations, 1)
	})

	t.Run("loser of a race returns the winner's order and leaves its stock to the scheduled release", func(t *testing.T) {
		t.Parallel()

		repository, cart, stock := &fakeRepository{}, &fakeCart{items: inCart}, &fakeStock{}
		svc := newCheckout(repository, cart, stock)
		winner, err := svc.Checkout(context.Background(), customer, "pay-button")
		require.NoError(t, err)
		repository.hideKeyOnce = true
		repository.bought = nil
		cart.items = inCart

		loser, err := svc.Checkout(context.Background(), customer, "pay-button")

		require.NoError(t, err)
		assert.Equal(t, winner.ID, loser.ID)
		assert.Len(t, repository.orders, 1)
		require.Len(t, stock.reservations, 2)
		assert.Equal(t, winner.ReservationID, stock.reservations[0])
		assert.Equal(t, stock.reservations, repository.scheduled)
		assert.Nil(t, repository.dropped)
	})
}
