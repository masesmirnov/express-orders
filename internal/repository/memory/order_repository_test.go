package memory_test

import (
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/repository/memory"
)

const reservationID = "0193b0a6-7c1e-7000-8000-000000000001"

func claimOne(ctx context.Context, store outbox.Store) (outbox.Message, bool, error) {
	messages, err := store.Claim(ctx, 1)
	if err != nil || len(messages) == 0 {
		return outbox.Message{}, false, err
	}
	return messages[0], true, nil
}

func drain(t *testing.T, repository *memory.OrderRepository) map[string][]outbox.Message {
	t.Helper()

	messages := map[string][]outbox.Message{}
	for {
		message, found, err := claimOne(context.Background(), repository)
		require.NoError(t, err)
		if !found {
			return messages
		}
		messages[message.Kind] = append(messages[message.Kind], message)
		require.NoError(t, repository.Delete(context.Background(), message.ID))
	}
}

func TestOrderRepository_OrderTakesOverScheduledRelease(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	reserved := newOrder(t)
	reserved.ReservationID = reservationID

	t.Run("order with a scheduled release is stored and nothing is released", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, 0))

		_, err := repository.Create(ctx, reserved)
		require.NoError(t, err)

		assert.Empty(t, drain(t, repository)[outbox.KindReleaseReservation])
	})

	t.Run("order is rejected when the release has started", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, 0))
		_, started, err := claimOne(ctx, repository)
		require.NoError(t, err)
		require.True(t, started)

		_, err = repository.Create(ctx, reserved)

		require.ErrorIs(t, err, order.ErrReservationExpired)
	})

	t.Run("order is rejected when nothing was scheduled", func(t *testing.T) {
		t.Parallel()

		_, err := memory.NewOrderRepository().Create(ctx, reserved)

		require.ErrorIs(t, err, order.ErrReservationExpired)
	})

	t.Run("dropped release is not delivered", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, 0))
		require.NoError(t, repository.DropRelease(ctx, reservationID))

		_, found, err := claimOne(ctx, repository)
		require.NoError(t, err)
		assert.False(t, found)
	})
}

func TestOrderRepository_Outbox(t *testing.T) {
	t.Parallel()

	ctx := context.Background()

	t.Run("release waits for its time", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, time.Hour))

		_, found, err := claimOne(ctx, repository)
		require.NoError(t, err)
		assert.False(t, found)
	})

	t.Run("claimed message is hidden until deleted or retried", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, 0))

		claimed, found, err := claimOne(ctx, repository)
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, outbox.Message{ID: 1, Kind: outbox.KindReleaseReservation, Key: reservationID, Attempts: 1}, claimed)

		_, found, err = claimOne(ctx, repository)
		require.NoError(t, err)
		assert.False(t, found)

		require.NoError(t, repository.Delete(ctx, claimed.ID))
	})

	t.Run("cancelled order with a reservation queues its release", func(t *testing.T) {
		t.Parallel()

		repository := memory.NewOrderRepository()
		require.NoError(t, repository.ScheduleRelease(ctx, reservationID, time.Hour))
		reserved := newOrder(t)
		reserved.ReservationID = reservationID
		created, err := repository.Create(ctx, reserved)
		require.NoError(t, err)

		require.NoError(t, created.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
		_, err = repository.Update(ctx, created)
		require.NoError(t, err)

		releases := drain(t, repository)[outbox.KindReleaseReservation]
		require.Len(t, releases, 1)
		assert.Equal(t, reservationID, releases[0].Key)
	})
}

func TestOrderRepository_OrderEvents(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	repository := memory.NewOrderRepository()
	created, err := repository.Create(ctx, newOrder(t))
	require.NoError(t, err)
	other, err := repository.Create(ctx, newOrder(t))
	require.NoError(t, err)
	require.NoError(t, created.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
	_, err = repository.Update(ctx, created)
	require.NoError(t, err)

	decode := func(message outbox.Message) order.Event {
		var event order.Event
		require.NoError(t, json.Unmarshal(message.Payload, &event))
		return event
	}

	first, found, err := claimOne(ctx, repository)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, outbox.KindOrderEvent, first.Kind)
	assert.Equal(t, "1", first.Key)
	assert.Equal(t, order.EventCreated, decode(first).Type)

	second, found, err := claimOne(ctx, repository)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, other.ID, decode(second).OrderID, "the next event of order 1 must wait for the first one")

	_, found, err = claimOne(ctx, repository)
	require.NoError(t, err)
	assert.False(t, found)

	require.NoError(t, repository.Delete(ctx, first.ID))
	third, found, err := claimOne(ctx, repository)
	require.NoError(t, err)
	require.True(t, found)
	changed := decode(third)
	assert.Equal(t, order.EventStatusChanged, changed.Type)
	assert.Equal(t, created.ID, changed.OrderID)
	assert.Equal(t, order.StatusProcessing, changed.Status)
	assert.Equal(t, 2, changed.Version)
}

func newOrder(t *testing.T) order.Order {
	t.Helper()

	created, err := order.New(1, []order.Item{{Name: "Keyboard", Quantity: 1, Price: 500000}}, time.Now().UTC())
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

	orders, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
	require.NoError(t, err)
	first.History, second.History = nil, nil
	assert.Equal(t, []order.Order{first, second}, orders)
}

func TestOrderRepository_ListFilter(t *testing.T) {
	t.Parallel()

	repository := memory.NewOrderRepository()
	for i := 0; i < 5; i++ {
		created, err := repository.Create(context.Background(), newOrder(t))
		require.NoError(t, err)
		if i%2 == 1 {
			require.NoError(t, created.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
			_, err = repository.Update(context.Background(), created)
			require.NoError(t, err)
		}
	}

	tests := []struct {
		name    string
		filter  order.ListFilter
		wantIDs []int64
	}{
		{name: "first page", filter: order.ListFilter{Limit: 2}, wantIDs: []int64{1, 2}},
		{name: "newest first", filter: order.ListFilter{Limit: 2, NewestFirst: true}, wantIDs: []int64{5, 4}},
		{name: "newest first with offset and status", filter: order.ListFilter{Status: order.StatusNew, Limit: 2, Offset: 1, NewestFirst: true}, wantIDs: []int64{3, 1}},
		{name: "second page", filter: order.ListFilter{Limit: 2, Offset: 2}, wantIDs: []int64{3, 4}},
		{name: "last page is shorter", filter: order.ListFilter{Limit: 2, Offset: 4}, wantIDs: []int64{5}},
		{name: "offset beyond the end", filter: order.ListFilter{Limit: 2, Offset: 10}, wantIDs: []int64{}},
		{name: "by status", filter: order.ListFilter{Status: order.StatusProcessing, Limit: 10}, wantIDs: []int64{2, 4}},
		{name: "by status with offset", filter: order.ListFilter{Status: order.StatusNew, Limit: 10, Offset: 1}, wantIDs: []int64{3, 5}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			orders, err := repository.List(context.Background(), tt.filter)

			require.NoError(t, err)
			ids := make([]int64, 0, len(orders))
			for _, item := range orders {
				ids = append(ids, item.ID)
			}
			assert.Equal(t, tt.wantIDs, ids)
		})
	}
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

	listed, err := repository.List(context.Background(), order.ListFilter{Limit: 10})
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
	assert.Equal(t, created.Version+1, updated.Version)

	_, err = repository.Update(context.Background(), created)
	require.ErrorIs(t, err, order.ErrConcurrentUpdate)

	stored, err := repository.GetByID(context.Background(), created.ID)
	require.NoError(t, err)
	assert.Equal(t, order.StatusProcessing, stored.Status)
	assert.Len(t, stored.History, 2)

	missing := updated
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

	orders, err := repository.List(context.Background(), order.ListFilter{Limit: clients})
	require.NoError(t, err)
	require.Len(t, orders, clients)

	seen := make(map[int64]bool, clients)
	for _, item := range orders {
		assert.False(t, seen[item.ID])
		seen[item.ID] = true
	}
}
