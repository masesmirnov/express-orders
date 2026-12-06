package service_test

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"slices"
	"sync"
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
	mu        sync.Mutex
	items     []order.CartItem
	itemsErr  error
	removeErr error
}

func (c *fakeCart) Items(context.Context, int64) ([]order.CartItem, error) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return slices.Clone(c.items), c.itemsErr
}

func (c *fakeCart) Remove(_ context.Context, _ int64, bought []order.CartItem) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if c.removeErr != nil {
		return c.removeErr
	}
	left := make([]order.CartItem, 0, len(c.items))
	for _, item := range c.items {
		if !slices.ContainsFunc(bought, item.SameRow) {
			left = append(left, item)
		}
	}
	c.items = left
	return nil
}

var cartOpened = time.Date(2026, 12, 3, 10, 0, 0, 0, time.UTC)

func cartRow(productID int64, quantity, changedAfterMinutes int) order.CartItem {
	return order.CartItem{
		ProductID: productID,
		Quantity:  quantity,
		UpdatedAt: cartOpened.Add(time.Duration(changedAfterMinutes) * time.Minute),
	}
}

type fakeStock struct {
	mu           sync.Mutex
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
	s.mu.Lock()
	s.reservations = append(s.reservations, reservationID)
	s.reserved = items
	s.mu.Unlock()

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

	inCart := []order.CartItem{cartRow(1, 2, 0), cartRow(4, 1, 1)}
	wanted := []order.StockItem{{ProductID: 1, Quantity: 2}, {ProductID: 4, Quantity: 1}}

	t.Run("creates an order from the cart", func(t *testing.T) {
		t.Parallel()

		repository, cart, stock := &fakeRepository{}, &fakeCart{items: inCart}, &fakeStock{}
		svc := newCheckout(repository, cart, stock)

		created, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})

		require.NoError(t, err)
		assert.Equal(t, customer.UserID, created.CustomerID)
		assert.Equal(t, int64(3*8990), created.TotalPrice)
		assert.Equal(t, order.StatusNew, created.Status)
		require.Len(t, created.Items, 2)
		assert.Equal(t, int64(1), created.Items[0].ProductID)
		assert.Equal(t, wanted, stock.reserved)
		assert.Equal(t, []string{created.ReservationID}, stock.reservations)
		assert.Equal(t, []string{created.ReservationID}, repository.scheduled)
		assert.Nil(t, repository.dropped)
		assert.Empty(t, cart.items)
		assert.Equal(t, inCart, repository.bought)
	})

	tooMany := make([]order.CartItem, 0, order.MaxItems+1)
	for id := range order.MaxItems + 1 {
		tooMany = append(tooMany, cartRow(int64(id+1), 1, 0))
	}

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
		{name: "nothing is reserved for too many products", cart: &fakeCart{items: tooMany}, stock: &fakeStock{}, repository: &fakeRepository{}, wantErr: order.ErrInvalidOrder},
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

			_, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})

			require.ErrorIs(t, err, tt.wantErr)
			assert.Len(t, tt.repository.scheduled, tt.wantScheduled)
			assert.Len(t, tt.repository.dropped, tt.wantDropped)
			assert.Empty(t, tt.repository.bought)
			assert.Empty(t, tt.repository.orders)
		})
	}

	t.Run("order stays when the cart cannot be cleaned, the removal waits", func(t *testing.T) {
		t.Parallel()

		repository := &fakeRepository{}
		cart := &fakeCart{items: inCart, removeErr: errors.New("cart is down")}
		svc := newCheckout(repository, cart, &fakeStock{})

		created, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})

		require.NoError(t, err)
		assert.Equal(t, int64(1), created.ID)
		assert.Nil(t, repository.dropped)
		assert.Equal(t, inCart, repository.bought)
		assert.Equal(t, inCart, cart.items)
	})

	t.Run("unavailable without catalog and cart", func(t *testing.T) {
		t.Parallel()

		svc := service.NewOrderService(&fakeRepository{}, nil)

		_, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})

		require.ErrorIs(t, err, order.ErrCheckoutUnavailable)
	})
}

func TestOrderService_Checkout_ReservationExpiresBeforeTheOrderIsSaved(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	cart := &fakeCart{items: []order.CartItem{cartRow(1, 2, 0)}}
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

	_, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})

	require.ErrorIs(t, err, order.ErrReservationExpired)
	assert.Len(t, cart.items, 1)
	orders, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
	require.NoError(t, err)
	assert.Empty(t, orders)
}

func TestOrderService_Checkout_BoughtItemsAreNotSoldTwice(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name       string
		afterOrder func(cart *fakeCart)
		wantErr    error
		wantOrders int
		wantBought []order.StockItem
	}{
		{
			name:       "the same cart again gives no second order",
			afterOrder: func(*fakeCart) {},
			wantErr:    order.ErrEmptyCart,
			wantOrders: 1,
		},
		{
			name: "what the customer added after the order is bought",
			afterOrder: func(cart *fakeCart) {
				cart.items = append(cart.items, cartRow(9, 1, 5))
			},
			wantOrders: 2,
			wantBought: []order.StockItem{{ProductID: 9, Quantity: 1}},
		},
		{
			name: "a product whose quantity the customer changed is bought again",
			afterOrder: func(cart *fakeCart) {
				cart.items[0] = cartRow(1, 5, 5)
			},
			wantOrders: 2,
			wantBought: []order.StockItem{{ProductID: 1, Quantity: 5}},
		},
		{
			name: "the same product in the same quantity put again is bought again",
			afterOrder: func(cart *fakeCart) {
				cart.items[0] = cartRow(1, 2, 5)
			},
			wantOrders: 2,
			wantBought: []order.StockItem{{ProductID: 1, Quantity: 2}},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repository := memory.NewOrderRepository()
			cart := &fakeCart{items: []order.CartItem{cartRow(1, 2, 0), cartRow(4, 1, 1)}, removeErr: errors.New("cart is down")}
			stock := &fakeStock{}
			svc := newCheckout(repository, cart, stock)
			_, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{IdempotencyKey: "first"})
			require.NoError(t, err)
			require.Len(t, cart.items, 2)
			cart.removeErr = nil
			tt.afterOrder(cart)

			_, err = svc.Checkout(context.Background(), customer, order.CheckoutInput{IdempotencyKey: "second"})

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.wantBought, stock.reserved)
			}
			orders, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
			require.NoError(t, err)
			assert.Len(t, orders, tt.wantOrders)
		})
	}
}

func TestCheckout_RemoveFromCart(t *testing.T) {
	t.Parallel()

	inCart := []order.CartItem{cartRow(1, 2, 0), cartRow(4, 1, 1)}
	cart := &fakeCart{items: inCart}
	checkout := &service.Checkout{Cart: cart}
	stored, err := json.Marshal(order.CartRemoval{CustomerID: customer.UserID, Items: inCart[:1]})
	require.NoError(t, err)

	require.NoError(t, checkout.RemoveFromCart(context.Background(), stored))
	require.NoError(t, checkout.RemoveFromCart(context.Background(), stored))

	assert.Equal(t, inCart[1:], cart.items)
	require.Error(t, checkout.RemoveFromCart(context.Background(), []byte("{")))
}

func TestOrderService_CancelSchedulesRelease(t *testing.T) {
	t.Parallel()

	inCart := []order.CartItem{cartRow(1, 2, 0)}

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
			created, err := svc.Checkout(context.Background(), customer, order.CheckoutInput{})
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
