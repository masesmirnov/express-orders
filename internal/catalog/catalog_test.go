package catalog_test

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/catalog"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

func newService() *catalog.Service {
	return catalog.NewService(memory.NewProductRepository(
		catalog.Product{ID: 1, Name: "Молоко 3,2%", Price: 8990, Stock: 10},
		catalog.Product{ID: 2, Name: "Хлеб бородинский", Price: 5490, Stock: 3},
		catalog.Product{ID: 3, Name: "Сыр российский", Price: 32900, Stock: 0},
	))
}

func stock(t *testing.T, svc *catalog.Service, id int64) int32 {
	t.Helper()

	products, err := svc.GetProducts(context.Background(), []int64{id})
	require.NoError(t, err)
	require.Len(t, products, 1)
	return products[0].Stock
}

func TestService_ListProducts(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		limit   int
		offset  int
		wantIDs []int64
		wantErr error
	}{
		{name: "default page", wantIDs: []int64{1, 2, 3}},
		{name: "page size", limit: 2, wantIDs: []int64{1, 2}},
		{name: "offset", limit: 2, offset: 2, wantIDs: []int64{3}},
		{name: "offset beyond the end", limit: 2, offset: 10, wantIDs: []int64{}},
		{name: "negative limit", limit: -1, wantErr: catalog.ErrInvalidPage},
		{name: "limit above maximum", limit: catalog.MaxListLimit + 1, wantErr: catalog.ErrInvalidPage},
		{name: "negative offset", offset: -1, wantErr: catalog.ErrInvalidPage},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			products, err := newService().ListProducts(context.Background(), tt.limit, tt.offset)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			ids := make([]int64, 0, len(products))
			for _, product := range products {
				ids = append(ids, product.ID)
			}
			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestService_Reserve(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		items     []catalog.StockItem
		want      []catalog.ReservedItem
		wantErr   error
		wantStock map[int64]int32
	}{
		{
			name:  "takes quantities out of stock and returns names and prices",
			items: []catalog.StockItem{{ProductID: 2, Quantity: 1}, {ProductID: 1, Quantity: 4}},
			want: []catalog.ReservedItem{
				{ProductID: 1, Name: "Молоко 3,2%", Price: 8990, Quantity: 4},
				{ProductID: 2, Name: "Хлеб бородинский", Price: 5490, Quantity: 1},
			},
			wantStock: map[int64]int32{1: 6, 2: 2},
		},
		{
			name:      "the same product twice is summed",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 4}, {ProductID: 1, Quantity: 6}},
			want:      []catalog.ReservedItem{{ProductID: 1, Name: "Молоко 3,2%", Price: 8990, Quantity: 10}},
			wantStock: map[int64]int32{1: 0},
		},
		{
			name:      "nothing is taken when one product is short",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 1}, {ProductID: 2, Quantity: 4}},
			wantErr:   catalog.ErrOutOfStock,
			wantStock: map[int64]int32{1: 10, 2: 3},
		},
		{
			name:      "product with zero stock",
			items:     []catalog.StockItem{{ProductID: 3, Quantity: 1}},
			wantErr:   catalog.ErrOutOfStock,
			wantStock: map[int64]int32{3: 0},
		},
		{
			name:      "unknown product",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: 1}, {ProductID: 99, Quantity: 1}},
			wantErr:   catalog.ErrProductNotFound,
			wantStock: map[int64]int32{1: 10},
		},
		{name: "no items", items: nil, wantErr: catalog.ErrInvalidItems},
		{name: "zero quantity", items: []catalog.StockItem{{ProductID: 1, Quantity: 0}}, wantErr: catalog.ErrInvalidItems},
		{name: "negative quantity", items: []catalog.StockItem{{ProductID: 1, Quantity: -2}}, wantErr: catalog.ErrInvalidItems},
		{name: "bad product id", items: []catalog.StockItem{{ProductID: 0, Quantity: 1}}, wantErr: catalog.ErrInvalidItems},
		{
			name:      "too many items",
			items:     slices.Repeat([]catalog.StockItem{{ProductID: 1, Quantity: 1}}, catalog.MaxItems+1),
			wantErr:   catalog.ErrInvalidItems,
			wantStock: map[int64]int32{1: 10},
		},
		{
			name:      "sum of the same product does not fit into int32",
			items:     []catalog.StockItem{{ProductID: 1, Quantity: math.MaxInt32}, {ProductID: 1, Quantity: 1}},
			wantErr:   catalog.ErrInvalidItems,
			wantStock: map[int64]int32{1: 10},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc := newService()

			reserved, err := svc.Reserve(context.Background(), uuid.NewString(), tt.items)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
				assert.Equal(t, tt.want, reserved)
			}
			for id, want := range tt.wantStock {
				assert.Equal(t, want, stock(t, svc, id))
			}
		})
	}
}

func TestService_GetProducts(t *testing.T) {
	t.Parallel()

	ids := make([]int64, 0, catalog.MaxItems+1)
	for id := range catalog.MaxItems + 1 {
		ids = append(ids, int64(id+1))
	}

	tests := []struct {
		name    string
		ids     []int64
		wantIDs []int64
		wantErr error
	}{
		{name: "known and unknown ids", ids: []int64{2, 99}, wantIDs: []int64{2}},
		{name: "maximum number of ids", ids: ids[:catalog.MaxItems], wantIDs: []int64{1, 2, 3}},
		{name: "too many ids", ids: ids, wantErr: catalog.ErrInvalidItems},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			products, err := newService().GetProducts(context.Background(), tt.ids)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			ids := make([]int64, 0, len(products))
			for _, product := range products {
				ids = append(ids, product.ID)
			}
			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestService_Reserve_InvalidReservationID(t *testing.T) {
	t.Parallel()

	svc := newService()

	_, err := svc.Reserve(context.Background(), "not-a-uuid", []catalog.StockItem{{ProductID: 1, Quantity: 1}})

	require.ErrorIs(t, err, catalog.ErrInvalidReservation)
	assert.Equal(t, int32(10), stock(t, svc, 1))
}
