package order_test

import (
	"math"
	"math/big"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
)

func TestStatus_CanTransitionTo(t *testing.T) {
	t.Parallel()

	statuses := []order.Status{order.StatusNew, order.StatusProcessing, order.StatusCompleted, order.StatusCancelled}
	allowed := map[order.Status][]order.Status{
		order.StatusNew:        {order.StatusProcessing, order.StatusCancelled},
		order.StatusProcessing: {order.StatusCompleted, order.StatusCancelled},
	}

	for _, from := range statuses {
		for _, to := range statuses {
			t.Run(string(from)+" to "+string(to), func(t *testing.T) {
				t.Parallel()

				assert.Equal(t, slices.Contains(allowed[from], to), from.CanTransitionTo(to))
			})
		}
	}
}

func TestStatus_Valid(t *testing.T) {
	t.Parallel()

	tests := []struct {
		status order.Status
		want   bool
	}{
		{status: order.StatusNew, want: true},
		{status: order.StatusProcessing, want: true},
		{status: order.StatusCompleted, want: true},
		{status: order.StatusCancelled, want: true},
		{status: "", want: false},
		{status: "NEW", want: false},
		{status: "shipped", want: false},
	}

	for _, tt := range tests {
		t.Run(string(tt.status), func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.status.Valid())
		})
	}
}

func TestItem_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		item    order.Item
		wantErr error
	}{
		{name: "valid item", item: order.Item{Name: "Keyboard", Quantity: 1, Price: 1}},
		{name: "empty name", item: order.Item{Name: "", Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "blank name", item: order.Item{Name: " \t ", Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "name of maximum length in letters", item: order.Item{Name: strings.Repeat("я", order.MaxItemNameLength), Quantity: 1, Price: 1}},
		{name: "name above maximum length", item: order.Item{Name: strings.Repeat("я", order.MaxItemNameLength+1), Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "name with a zero byte", item: order.Item{Name: "Key\x00board", Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "name with a line break", item: order.Item{Name: "Key\nboard", Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "name is not valid UTF-8", item: order.Item{Name: "Key\xffboard", Quantity: 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "zero quantity", item: order.Item{Name: "Keyboard", Quantity: 0, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "negative quantity", item: order.Item{Name: "Keyboard", Quantity: -1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "maximum quantity", item: order.Item{Name: "Keyboard", Quantity: order.MaxItemQuantity, Price: 1}},
		{name: "quantity above maximum", item: order.Item{Name: "Keyboard", Quantity: order.MaxItemQuantity + 1, Price: 1}, wantErr: order.ErrInvalidOrder},
		{name: "zero price", item: order.Item{Name: "Keyboard", Quantity: 1, Price: 0}, wantErr: order.ErrInvalidOrder},
		{name: "negative price", item: order.Item{Name: "Keyboard", Quantity: 1, Price: -1}, wantErr: order.ErrInvalidOrder},
		{name: "maximum price", item: order.Item{Name: "Keyboard", Quantity: 1, Price: math.MaxInt64}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.item.Validate()

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNew(t *testing.T) {
	t.Parallel()

	keyboard := order.Item{Name: "Keyboard", Quantity: 1, Price: 1}
	many := func(n int) []order.Item {
		return slices.Repeat([]order.Item{keyboard}, n)
	}

	tests := []struct {
		name       string
		customerID int64
		items      []order.Item
		wantTotal  int64
		wantErr    error
	}{
		{
			name:       "total is the sum of price times quantity",
			customerID: 1,
			items:      []order.Item{{Name: "Keyboard", Quantity: 2, Price: 500000}, {Name: "Mouse", Quantity: 3, Price: 150050}},
			wantTotal:  1450150,
		},
		{name: "no items", customerID: 1, items: nil, wantErr: order.ErrInvalidOrder},
		{name: "maximum number of items", customerID: 1, items: many(order.MaxItems), wantTotal: order.MaxItems},
		{name: "too many items", customerID: 1, items: many(order.MaxItems + 1), wantErr: order.ErrInvalidOrder},
		{name: "invalid item", customerID: 1, items: []order.Item{keyboard, {Name: "Mouse", Quantity: 0, Price: 1}}, wantErr: order.ErrInvalidOrder},
		{
			name:       "total equals the largest int64",
			customerID: 1,
			items:      []order.Item{{Name: "Gold", Quantity: 1, Price: math.MaxInt64 - 1}, keyboard},
			wantTotal:  math.MaxInt64,
		},
		{
			name:       "total is one above the largest int64",
			customerID: 1,
			items:      []order.Item{{Name: "Gold", Quantity: 1, Price: math.MaxInt64}, keyboard},
			wantErr:    order.ErrInvalidOrder,
		},
		{
			name:       "price times quantity does not fit into int64",
			customerID: 1,
			items:      []order.Item{{Name: "Gold", Quantity: 2, Price: math.MaxInt64/2 + 1}},
			wantErr:    order.ErrInvalidOrder,
		},
		{name: "zero customer id", customerID: 0, items: []order.Item{keyboard}, wantErr: order.ErrInvalidOrder},
		{name: "negative customer id", customerID: -1, items: []order.Item{keyboard}, wantErr: order.ErrInvalidOrder},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			now := time.Date(2026, 12, 3, 10, 15, 0, 0, time.UTC)

			created, err := order.New(tt.customerID, tt.items, now)

			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.customerID, created.CustomerID)
			assert.Equal(t, tt.items, created.Items)
			assert.Equal(t, tt.wantTotal, created.TotalPrice)
			assert.Equal(t, order.StatusNew, created.Status)
			assert.Equal(t, []order.StatusChange{{Status: order.StatusNew, ChangedAt: now}}, created.History)
		})
	}
}

func FuzzNew(f *testing.F) {
	f.Add(int64(1), "Keyboard", 2, int64(500000), 3, int64(150050))
	f.Add(int64(1), "Gold", 1, int64(math.MaxInt64), 1, int64(1))
	f.Add(int64(0), "Key\x00board", math.MaxInt32+1, int64(-1), 0, int64(0))

	f.Fuzz(func(t *testing.T, customerID int64, name string, firstQuantity int, firstPrice int64, secondQuantity int, secondPrice int64) {
		items := []order.Item{
			{Name: name, Quantity: firstQuantity, Price: firstPrice},
			{Name: "Mouse", Quantity: secondQuantity, Price: secondPrice},
		}

		created, err := order.New(customerID, items, time.Now())

		if err != nil {
			require.ErrorIs(t, err, order.ErrInvalidOrder)
			return
		}
		sum := new(big.Int)
		for _, item := range items {
			sum.Add(sum, new(big.Int).Mul(big.NewInt(item.Price), big.NewInt(int64(item.Quantity))))
		}
		require.True(t, sum.IsInt64(), "total %s does not fit into int64", sum)
		assert.Equal(t, sum.Int64(), created.TotalPrice)
	})
}

func TestNew_DoesNotShareItemsWithCaller(t *testing.T) {
	t.Parallel()

	items := []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}}

	created, err := order.New(1, items, time.Now())
	require.NoError(t, err)
	items[0].Name = "changed"

	assert.Equal(t, "Keyboard", created.Items[0].Name)
}

func TestOrder_ChangeStatus_KeepsOrderOnError(t *testing.T) {
	t.Parallel()

	created, err := order.New(1, []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}}, time.Now())
	require.NoError(t, err)

	err = created.ChangeStatus(order.StatusCompleted, time.Now())

	require.ErrorIs(t, err, order.ErrInvalidStatusTransition)
	assert.Equal(t, order.StatusNew, created.Status)
	assert.Len(t, created.History, 1)
}
