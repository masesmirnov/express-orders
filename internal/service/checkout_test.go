package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
	"github.com/masesmirnov/express-orders/internal/service"
)

type fakeCart struct {
	items    []order.StockItem
	itemsErr error
	clearErr error
	cleared  bool
}

func (c *fakeCart) Items(context.Context, int64) ([]order.StockItem, error) {
	return c.items, c.itemsErr
}

func (c *fakeCart) Clear(context.Context, int64) error {
	if c.clearErr != nil {
		return c.clearErr
	}
	c.cleared = true
	return nil
}

type fakeStock struct {
	reserveErr   error
	onReserve    func()
	reservations []string
	reserved     []order.StockItem
}

func (s *fakeStock) Reserve(_ context.Context, reservationID string, items []order.StockItem) ([]order.Item, error) {
	if s.reserveErr != nil {
		return nil, s.reserveErr
	}
	if s.onReserve != nil {
		s.onReserve()
	}
	s.reservations = append(s.reservations, reservationID)
	s.reserved = items

	priced := make([]order.Item, 0, len(items))
	for _, item := range items {
		priced = append(priced, order.Item{ProductID: item.ProductID, Name: "Молоко 3,2%", Quantity: item.Quantity, Price: 8990})
	}
	return priced, nil
}

func claimOne(ctx context.Context, store outbox.Store) (outbox.Message, bool, error) {
	messages, err := store.Claim(ctx, 1)
	if err != nil || len(messages) == 0 {
		return outbox.Message{}, false, err
	}
	return messages[0], true, nil
}

func drain(t *testing.T, repository *memory.OrderRepository) map[string][]string {
	t.Helper()

	keys := map[string][]string{}
	for {
		message, found, err := claimOne(context.Background(), repository)
		require.NoError(t, err)
		if !found {
			return keys
		}
		keys[message.Kind] = append(keys[message.Kind], message.Key)
		require.NoError(t, repository.Delete(context.Background(), message.ID))
	}
}

func newCheckout(repository order.Repository, cart *fakeCart, stock *fakeStock) *service.OrderService {
	return service.NewOrderService(repository, &service.Checkout{
		Cart:           cart,
		Stock:          stock,
		ReservationTTL: time.Minute,
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
}

func TestOrderService_Checkout(t *testing.T) {
	t.Parallel()

	inCart := []order.StockItem{{ProductID: 1, Quantity: 2}, {ProductID: 4, Quantity: 1}}

	t.Run("creates an order from the cart", func(t *testing.T) {
		t.Parallel()

		repository, cart, stock := &fakeRepository{}, &fakeCart{items: inCart}, &fakeStock{}
		svc := newCheckout(repository, cart, stock)

		created, err := svc.Checkout(context.Background(), customer, "")

		require.NoError(t, err)
		assert.Equal(t, customer.UserID, created.CustomerID)
		assert.Equal(t, int64(3*8990), created.TotalPrice)
		assert.Equal(t, order.StatusNew, created.Status)
		require.Len(t, created.Items, 2)
		assert.Equal(t, int64(1), created.Items[0].ProductID)
		assert.Equal(t, inCart, stock.reserved)
		assert.Equal(t, []string{created.ReservationID}, stock.reservations)
		assert.Equal(t, []string{created.ReservationID}, repository.scheduled)
		assert.Nil(t, repository.dropped)
		assert.True(t, cart.cleared)
	})

	failures := []struct {
		name          string
		cart          *fakeCart
		stock         *fakeStock
		repository    *fakeRepository
		wantErr       error
		wantScheduled int
		wantDropped   int
	}{
		{name: "empty cart", cart: &fakeCart{}, stock: &fakeStock{}, repository: &fakeRepository{}, wantErr: order.ErrEmptyCart},
		{name: "cart service fails", cart: &fakeCart{itemsErr: errStorage}, stock: &fakeStock{}, repository: &fakeRepository{}, wantErr: errStorage},
		{
			name:       "nothing is reserved when the release cannot be scheduled",
			cart:       &fakeCart{items: inCart},
			stock:      &fakeStock{},
			repository: &fakeRepository{scheduleErr: errStorage},
			wantErr:    errStorage,
		},
		{
			name:          "not enough stock, the release is dropped",
			cart:          &fakeCart{items: inCart},
			stock:         &fakeStock{reserveErr: order.ErrOutOfStock},
			repository:    &fakeRepository{},
			wantErr:       order.ErrOutOfStock,
			wantScheduled: 1,
			wantDropped:   1,
		},
		{
			name:          "product is gone, the release is dropped",
			cart:          &fakeCart{items: inCart},
			stock:         &fakeStock{reserveErr: order.ErrProductUnavailable},
			repository:    &fakeRepository{},
			wantErr:       order.ErrProductUnavailable,
			wantScheduled: 1,
			wantDropped:   1,
		},
		{
			name:          "catalog does not answer, the release stays scheduled",
			cart:          &fakeCart{items: inCart},
			stock:         &fakeStock{reserveErr: context.DeadlineExceeded},
			repository:    &fakeRepository{},
			wantErr:       context.DeadlineExceeded,
			wantScheduled: 1,
		},
		{
			name:          "order is not saved, the release stays scheduled",
			cart:          &fakeCart{items: inCart},
			stock:         &fakeStock{},
			repository:    &fakeRepository{createErr: errStorage},
			wantErr:       errStorage,
			wantScheduled: 1,
		},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := newCheckout(tt.repository, tt.cart, tt.stock)

			_, err := svc.Checkout(context.Background(), customer, "")

			require.ErrorIs(t, err, tt.wantErr)
			assert.Len(t, tt.repository.scheduled, tt.wantScheduled)
			assert.Len(t, tt.repository.dropped, tt.wantDropped)
			assert.False(t, tt.cart.cleared)
			assert.Empty(t, tt.repository.orders)
		})
	}

	t.Run("order stays when the cart is not cleared", func(t *testing.T) {
		t.Parallel()

		repository := &fakeRepository{}
		svc := newCheckout(repository, &fakeCart{items: inCart, clearErr: errors.New("cart is down")}, &fakeStock{})

		created, err := svc.Checkout(context.Background(), customer, "")

		require.NoError(t, err)
		assert.Equal(t, int64(1), created.ID)
		assert.Nil(t, repository.dropped)
	})

	t.Run("unavailable without catalog and cart", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.Checkout(context.Background(), customer, "")

		require.ErrorIs(t, err, order.ErrCheckoutUnavailable)
	})
}

func TestOrderService_Checkout_ReservationExpiresBeforeTheOrderIsSaved(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	cart := &fakeCart{items: []order.StockItem{{ProductID: 1, Quantity: 2}}}
	stock := &fakeStock{onReserve: func() {
		require.Eventually(t, func() bool {
			_, started, err := claimOne(context.Background(), repository)
			return err == nil && started
		}, time.Second, time.Millisecond)
	}}
	svc := service.NewOrderService(repository, &service.Checkout{
		Cart:           cart,
		Stock:          stock,
		ReservationTTL: time.Nanosecond,
		Logger:         slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})

	_, err := svc.Checkout(context.Background(), customer, "")

	require.ErrorIs(t, err, order.ErrReservationExpired)
	assert.False(t, cart.cleared)
	orders, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, orders)
}

func TestOrderService_CancelSchedulesRelease(t *testing.T) {
	t.Parallel()

	inCart := []order.StockItem{{ProductID: 1, Quantity: 2}}

	tests := []struct {
		name        string
		next        order.Status
		wantRelease bool
	}{
		{name: "cancelled order queues the release of its reservation", next: order.StatusCancelled, wantRelease: true},
		{name: "processing keeps the stock", next: order.StatusProcessing},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repository := memory.NewOrderRepository()
			svc := newCheckout(repository, &fakeCart{items: inCart}, &fakeStock{})
			created, err := svc.Checkout(context.Background(), customer, "")
			require.NoError(t, err)

			_, err = svc.UpdateStatus(context.Background(), operator, created.ID, tt.next)
			require.NoError(t, err)

			queued := drain(t, repository)
			assert.Equal(t, []string{"1", "1"}, queued[outbox.KindOrderEvent])
			if tt.wantRelease {
				assert.Equal(t, []string{created.ReservationID}, queued[outbox.KindReleaseReservation])
			} else {
				assert.Empty(t, queued[outbox.KindReleaseReservation])
			}
		})
	}

	t.Run("order without catalog products releases nothing", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		svc := newCheckout(repository, &fakeCart{}, &fakeStock{})
		created := newOrderIn(t, svc)

		_, err := svc.UpdateStatus(context.Background(), operator, created.ID, order.StatusCancelled)
		require.NoError(t, err)

		assert.Empty(t, drain(t, repository)[outbox.KindReleaseReservation])
	})
}
