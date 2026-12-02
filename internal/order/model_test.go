package order_test

import (
	"slices"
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
