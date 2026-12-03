package order_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
)

func TestOrder_LastEvent(t *testing.T) {
	t.Parallel()

	placedAt := time.Date(2026, 12, 3, 10, 15, 0, 0, time.UTC)
	cancelledAt := placedAt.Add(time.Minute)
	placed, err := order.New(7, []order.Item{{Name: "Keyboard", Quantity: 2, Price: 500000}}, placedAt)
	require.NoError(t, err)
	placed.ID = 42

	t.Run("new order", func(t *testing.T) {
		t.Parallel()

		assert.Equal(t, order.Event{
			Type:       order.EventCreated,
			OrderID:    42,
			CustomerID: 7,
			Status:     order.StatusNew,
			TotalPrice: 1000000,
			Version:    1,
			OccurredAt: placedAt,
		}, placed.LastEvent())
	})

	t.Run("status change", func(t *testing.T) {
		t.Parallel()

		cancelled := placed
		require.NoError(t, cancelled.ChangeStatus(order.StatusCancelled, cancelledAt))
		cancelled.Version++

		assert.Equal(t, order.Event{
			Type:       order.EventStatusChanged,
			OrderID:    42,
			CustomerID: 7,
			Status:     order.StatusCancelled,
			TotalPrice: 1000000,
			Version:    2,
			OccurredAt: cancelledAt,
		}, cancelled.LastEvent())
	})
}
