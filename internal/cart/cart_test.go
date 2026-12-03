package cart_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/cart"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

func withoutTime(items []cart.Item) []cart.Item {
	plain := make([]cart.Item, 0, len(items))
	for _, item := range items {
		plain = append(plain, cart.Item{ProductID: item.ProductID, Quantity: item.Quantity})
	}
	return plain
}

func TestService_SetItem(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		userID  int64
		item    cart.Item
		want    []cart.Item
		wantErr error
	}{
		{name: "adds a product", userID: 1, item: cart.Item{ProductID: 7, Quantity: 2}, want: []cart.Item{{ProductID: 5, Quantity: 1}, {ProductID: 7, Quantity: 2}}},
		{name: "replaces the quantity", userID: 1, item: cart.Item{ProductID: 5, Quantity: 4}, want: []cart.Item{{ProductID: 5, Quantity: 4}}},
		{name: "zero removes the product", userID: 1, item: cart.Item{ProductID: 5, Quantity: 0}, want: []cart.Item{}},
		{name: "removing a missing product is fine", userID: 1, item: cart.Item{ProductID: 9, Quantity: 0}, want: []cart.Item{{ProductID: 5, Quantity: 1}}},
		{name: "maximum quantity", userID: 1, item: cart.Item{ProductID: 5, Quantity: cart.MaxQuantity}, want: []cart.Item{{ProductID: 5, Quantity: cart.MaxQuantity}}},
		{name: "above maximum", userID: 1, item: cart.Item{ProductID: 5, Quantity: cart.MaxQuantity + 1}, wantErr: cart.ErrInvalidItem},
		{name: "negative quantity", userID: 1, item: cart.Item{ProductID: 5, Quantity: -1}, wantErr: cart.ErrInvalidItem},
		{name: "bad product id", userID: 1, item: cart.Item{ProductID: 0, Quantity: 1}, wantErr: cart.ErrInvalidItem},
		{name: "bad user id", userID: 0, item: cart.Item{ProductID: 5, Quantity: 1}, wantErr: cart.ErrInvalidItem},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := cart.NewService(memory.NewCartRepository())
			_, err := svc.SetItem(context.Background(), 1, cart.Item{ProductID: 5, Quantity: 1})
			require.NoError(t, err)

			items, err := svc.SetItem(context.Background(), tt.userID, tt.item)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, withoutTime(items))
		})
	}
}

func TestService_RemoveItems(t *testing.T) {
	t.Parallel()

	inCart := []cart.Item{{ProductID: 5, Quantity: 1}, {ProductID: 7, Quantity: 2}}

	tests := []struct {
		name      string
		userID    int64
		afterRead func(t *testing.T, svc *cart.Service)
		remove    func(read []cart.Item) []cart.Item
		want      []cart.Item
		wantErr   error
	}{
		{name: "removes the rows that were read", userID: 1, want: []cart.Item{}},
		{
			name:   "keeps a row that was put again after it was read",
			userID: 1,
			afterRead: func(t *testing.T, svc *cart.Service) {
				_, err := svc.SetItem(context.Background(), 1, cart.Item{ProductID: 7, Quantity: 2})
				require.NoError(t, err)
			},
			want: []cart.Item{{ProductID: 7, Quantity: 2}},
		},
		{
			name:   "product that is not in the cart is fine",
			userID: 1,
			remove: func(read []cart.Item) []cart.Item {
				return []cart.Item{{ProductID: 9, Quantity: 1, UpdatedAt: read[0].UpdatedAt}}
			},
			want: inCart,
		},
		{name: "empty list removes nothing", userID: 1, remove: func([]cart.Item) []cart.Item { return nil }, want: inCart},
		{name: "another user's cart stays", userID: 2, want: inCart},
		{name: "bad user id", userID: 0, wantErr: cart.ErrInvalidItem},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := cart.NewService(memory.NewCartRepository())
			for _, item := range inCart {
				_, err := svc.SetItem(context.Background(), 1, item)
				require.NoError(t, err)
			}
			read, err := svc.Get(context.Background(), 1)
			require.NoError(t, err)
			if tt.afterRead != nil {
				tt.afterRead(t, svc)
			}
			remove := read
			if tt.remove != nil {
				remove = tt.remove(read)
			}

			err = svc.RemoveItems(context.Background(), tt.userID, remove)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			left, err := svc.Get(context.Background(), 1)
			require.NoError(t, err)
			assert.Equal(t, tt.want, withoutTime(left))
		})
	}
}

func TestService_CartsAreSeparate(t *testing.T) {
	t.Parallel()

	svc := cart.NewService(memory.NewCartRepository())
	_, err := svc.SetItem(context.Background(), 1, cart.Item{ProductID: 5, Quantity: 1})
	require.NoError(t, err)
	_, err = svc.SetItem(context.Background(), 2, cart.Item{ProductID: 6, Quantity: 3})
	require.NoError(t, err)

	require.NoError(t, svc.Clear(context.Background(), 1))

	first, err := svc.Get(context.Background(), 1)
	require.NoError(t, err)
	assert.Empty(t, first)

	second, err := svc.Get(context.Background(), 2)
	require.NoError(t, err)
	assert.Equal(t, []cart.Item{{ProductID: 6, Quantity: 3}}, withoutTime(second))

	_, err = svc.Get(context.Background(), 0)
	require.ErrorIs(t, err, cart.ErrInvalidItem)
	require.ErrorIs(t, svc.Clear(context.Background(), -1), cart.ErrInvalidItem)
}
