package service_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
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
	reservations []string
	reserved     []order.StockItem
	released     []string
}

func (s *fakeStock) Reserve(_ context.Context, reservationID string, items []order.StockItem) ([]order.Item, error) {
	if s.reserveErr != nil {
		return nil, s.reserveErr
	}
	s.reservations = append(s.reservations, reservationID)
	s.reserved = items

	priced := make([]order.Item, 0, len(items))
	for _, item := range items {
		priced = append(priced, order.Item{ProductID: item.ProductID, Name: "Молоко 3,2%", Quantity: item.Quantity, Price: 8990})
	}
	return priced, nil
}

func (s *fakeStock) Release(_ context.Context, reservationID string) error {
	s.released = append(s.released, reservationID)
	return nil
}

func newCheckout(repository *fakeRepository, cart *fakeCart, stock *fakeStock) *service.OrderService {
	return service.NewOrderService(repository, &service.Checkout{
		Cart:   cart,
		Stock:  stock,
		Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
}

func TestOrderService_Checkout(t *testing.T) {
	t.Parallel()

	inCart := []order.StockItem{{ProductID: 1, Quantity: 2}, {ProductID: 4, Quantity: 1}}

	t.Run("creates an order from the cart", func(t *testing.T) {
		t.Parallel()

		cart, stock := &fakeCart{items: inCart}, &fakeStock{}
		svc := newCheckout(&fakeRepository{}, cart, stock)

		created, err := svc.Checkout(context.Background(), customer, "")

		require.NoError(t, err)
		assert.Equal(t, customer.UserID, created.CustomerID)
		assert.Equal(t, int64(3*8990), created.TotalPrice)
		assert.Equal(t, order.StatusNew, created.Status)
		require.Len(t, created.Items, 2)
		assert.Equal(t, int64(1), created.Items[0].ProductID)
		assert.Equal(t, inCart, stock.reserved)
		assert.Equal(t, stock.reservations, []string{created.ReservationID})
		assert.Nil(t, stock.released)
		assert.True(t, cart.cleared)
	})

	failures := []struct {
		name         string
		cart         *fakeCart
		stock        *fakeStock
		repository   *fakeRepository
		wantErr      error
		wantReleased bool
	}{
		{name: "empty cart", cart: &fakeCart{}, stock: &fakeStock{}, repository: &fakeRepository{}, wantErr: order.ErrEmptyCart},
		{name: "cart service fails", cart: &fakeCart{itemsErr: errStorage}, stock: &fakeStock{}, repository: &fakeRepository{}, wantErr: errStorage},
		{name: "not enough stock", cart: &fakeCart{items: inCart}, stock: &fakeStock{reserveErr: order.ErrOutOfStock}, repository: &fakeRepository{}, wantErr: order.ErrOutOfStock},
		{
			name:         "order is not saved, stock goes back",
			cart:         &fakeCart{items: inCart},
			stock:        &fakeStock{},
			repository:   &fakeRepository{createErr: errStorage},
			wantErr:      errStorage,
			wantReleased: true,
		},
	}

	for _, tt := range failures {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := newCheckout(tt.repository, tt.cart, tt.stock)

			_, err := svc.Checkout(context.Background(), customer, "")

			require.ErrorIs(t, err, tt.wantErr)
			if tt.wantReleased {
				assert.Equal(t, tt.stock.reservations, tt.stock.released)
			} else {
				assert.Nil(t, tt.stock.released)
			}
			assert.False(t, tt.cart.cleared)
			assert.Empty(t, tt.repository.orders)
		})
	}

	t.Run("order stays when the cart is not cleared", func(t *testing.T) {
		t.Parallel()

		stock := &fakeStock{}
		svc := newCheckout(&fakeRepository{}, &fakeCart{items: inCart, clearErr: errors.New("cart is down")}, stock)

		created, err := svc.Checkout(context.Background(), customer, "")

		require.NoError(t, err)
		assert.Equal(t, int64(1), created.ID)
		assert.Nil(t, stock.released)
	})

	t.Run("unavailable without catalog and cart", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.Checkout(context.Background(), customer, "")

		require.ErrorIs(t, err, order.ErrCheckoutUnavailable)
	})
}

func TestOrderService_CancelReturnsStock(t *testing.T) {
	t.Parallel()

	inCart := []order.StockItem{{ProductID: 1, Quantity: 2}}

	tests := []struct {
		name         string
		next         order.Status
		wantReleased bool
	}{
		{name: "cancelled order gives the stock back", next: order.StatusCancelled, wantReleased: true},
		{name: "processing keeps the stock", next: order.StatusProcessing},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stock := &fakeStock{}
			svc := newCheckout(&fakeRepository{}, &fakeCart{items: inCart}, stock)
			created, err := svc.Checkout(context.Background(), customer, "")
			require.NoError(t, err)

			_, err = svc.UpdateStatus(context.Background(), operator, created.ID, tt.next)

			require.NoError(t, err)
			if tt.wantReleased {
				assert.Equal(t, []string{created.ReservationID}, stock.released)
			} else {
				assert.Nil(t, stock.released)
			}
		})
	}

	t.Run("order without catalog products releases nothing", func(t *testing.T) {
		t.Parallel()

		stock := &fakeStock{}
		svc := newCheckout(&fakeRepository{}, &fakeCart{}, stock)
		created := newOrderIn(t, svc)

		_, err := svc.UpdateStatus(context.Background(), operator, created.ID, order.StatusCancelled)

		require.NoError(t, err)
		assert.Nil(t, stock.released)
	})
}
