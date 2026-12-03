//go:build integration

package postgres_test

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
)

func newOutbox(t *testing.T) (*postgres.OrderRepository, *postgres.OutboxRepository) {
	t.Helper()

	return newRepository(t), postgres.NewOutboxRepository(pool)
}

func reservedOrder(t *testing.T) order.Order {
	t.Helper()

	reserved := newOrder(t)
	reserved.ReservationID = uuid.NewString()
	return reserved
}

func TestOutbox_ClaimHidesMessageUntilTheNextAttempt(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	reservationID := uuid.NewString()

	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), time.Hour))
	_, found, err := messages.Claim(ctx)
	require.NoError(t, err)
	assert.False(t, found, "a release must wait for its time")

	require.NoError(t, orders.ScheduleRelease(ctx, reservationID, 0))
	first, found, err := messages.Claim(ctx)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, outbox.KindReleaseReservation, first.Kind)
	assert.Equal(t, reservationID, first.Key)
	assert.Equal(t, 1, first.Attempts)

	_, found, err = messages.Claim(ctx)
	require.NoError(t, err)
	assert.False(t, found, "a claimed message must be hidden")

	pause := func() time.Duration {
		var seconds float64
		require.NoError(t, pool.QueryRow(ctx,
			`SELECT extract(epoch FROM available_at - now()) FROM outbox WHERE id = $1`, first.ID).Scan(&seconds))
		return time.Duration(seconds * float64(time.Second))
	}
	assert.InDelta(t, 5*time.Second, pause(), float64(time.Second))

	_, err = pool.Exec(ctx, `UPDATE outbox SET available_at = now() WHERE id = $1`, first.ID)
	require.NoError(t, err)
	second, found, err := messages.Claim(ctx)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, first.ID, second.ID)
	assert.Equal(t, 2, second.Attempts)
	assert.InDelta(t, 10*time.Second, pause(), float64(time.Second))

	require.NoError(t, messages.Delete(ctx, second.ID))
	assert.Equal(t, 1, count(t, "outbox"))
}

func TestOutbox_PauseStopsGrowing(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), 0))
	_, err := pool.Exec(ctx, `UPDATE outbox SET attempts = 5000`)
	require.NoError(t, err)

	claimed, found, err := messages.Claim(ctx)

	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 5001, claimed.Attempts)
	var seconds float64
	require.NoError(t, pool.QueryRow(ctx, `SELECT extract(epoch FROM available_at - now()) FROM outbox`).Scan(&seconds))
	assert.InDelta(t, 320, seconds, 1)
}

func TestOutbox_OrderTakesOverScheduledRelease(t *testing.T) {
	ctx := context.Background()

	t.Run("order with a scheduled release is stored and nothing is released", func(t *testing.T) {
		orders, messages := newOutbox(t)
		reserved := reservedOrder(t)
		require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, 0))

		created, err := orders.Create(ctx, reserved)
		require.NoError(t, err)

		found, err := orders.GetByID(ctx, created.ID)
		require.NoError(t, err)
		assert.Equal(t, reserved.ReservationID, found.ReservationID)
		listed, err := orders.List(ctx, order.ListFilter{Limit: 10})
		require.NoError(t, err)
		require.Len(t, listed, 1)
		assert.Equal(t, reserved.ReservationID, listed[0].ReservationID)

		_, claimed, err := messages.Claim(ctx)
		require.NoError(t, err)
		assert.False(t, claimed)
		assert.Zero(t, count(t, "outbox"))
	})

	t.Run("order is rejected when the release has started", func(t *testing.T) {
		orders, messages := newOutbox(t)
		reserved := reservedOrder(t)
		require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, 0))
		_, started, err := messages.Claim(ctx)
		require.NoError(t, err)
		require.True(t, started)

		_, err = orders.Create(ctx, reserved)

		require.ErrorIs(t, err, order.ErrReservationExpired)
		assert.Zero(t, count(t, "orders"))
		assert.Equal(t, 1, count(t, "outbox"))
	})

	t.Run("order is rejected when nothing was scheduled", func(t *testing.T) {
		orders, _ := newOutbox(t)

		_, err := orders.Create(ctx, reservedOrder(t))

		require.ErrorIs(t, err, order.ErrReservationExpired)
		assert.Zero(t, count(t, "orders"))
	})

	t.Run("release stays scheduled when the order is a duplicate", func(t *testing.T) {
		orders, _ := newOutbox(t)
		first, second := reservedOrder(t), reservedOrder(t)
		first.IdempotencyKey, second.IdempotencyKey = "pay-button", "pay-button"
		require.NoError(t, orders.ScheduleRelease(ctx, first.ReservationID, time.Hour))
		require.NoError(t, orders.ScheduleRelease(ctx, second.ReservationID, time.Hour))
		_, err := orders.Create(ctx, first)
		require.NoError(t, err)

		_, err = orders.Create(ctx, second)

		require.ErrorIs(t, err, order.ErrDuplicateRequest)
		var left string
		require.NoError(t, pool.QueryRow(ctx, `SELECT key FROM outbox`).Scan(&left))
		assert.Equal(t, second.ReservationID, left)
	})
}

func TestOutbox_DropRelease(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	waiting, started := uuid.NewString(), uuid.NewString()
	require.NoError(t, orders.ScheduleRelease(ctx, started, 0))
	_, claimed, err := messages.Claim(ctx)
	require.NoError(t, err)
	require.True(t, claimed)
	require.NoError(t, orders.ScheduleRelease(ctx, waiting, time.Hour))

	require.NoError(t, orders.DropRelease(ctx, waiting))
	require.NoError(t, orders.DropRelease(ctx, started))

	var left string
	require.NoError(t, pool.QueryRow(ctx, `SELECT key FROM outbox`).Scan(&left))
	assert.Equal(t, started, left, "a release that has started must be finished by the worker")
}

func TestOutbox_CancelledOrderQueuesItsRelease(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	reserved := reservedOrder(t)
	require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, time.Hour))
	created, err := orders.Create(ctx, reserved)
	require.NoError(t, err)

	processing := created
	require.NoError(t, processing.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
	processing, err = orders.Update(ctx, processing)
	require.NoError(t, err)
	assert.Zero(t, count(t, "outbox"))

	stale := created
	require.NoError(t, stale.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
	_, err = orders.Update(ctx, stale)
	require.ErrorIs(t, err, order.ErrConcurrentUpdate)
	assert.Zero(t, count(t, "outbox"), "a rejected update must not queue a release")

	require.NoError(t, processing.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
	_, err = orders.Update(ctx, processing)
	require.NoError(t, err)

	release, found, err := messages.Claim(ctx)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, outbox.KindReleaseReservation, release.Kind)
	assert.Equal(t, reserved.ReservationID, release.Key)

	t.Run("order without a reservation queues nothing", func(t *testing.T) {
		plain, err := orders.Create(ctx, newOrder(t))
		require.NoError(t, err)
		require.NoError(t, plain.ChangeStatus(order.StatusCancelled, time.Now().UTC()))

		_, err = orders.Update(ctx, plain)

		require.NoError(t, err)
		assert.Equal(t, 1, count(t, "outbox"))
	})
}

func TestOutbox_ConcurrentWorkersClaimEveryMessageOnce(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()

	const total, workers = 60, 6
	for range total {
		require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), 0))
	}

	claimed := make(chan int64, total*2)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for {
				message, found, err := messages.Claim(ctx)
				if !assert.NoError(t, err) || !found {
					return
				}
				claimed <- message.ID
			}
		}()
	}
	wg.Wait()
	close(claimed)

	seen := make(map[int64]bool, total)
	for id := range claimed {
		assert.False(t, seen[id], "message %d was claimed twice", id)
		seen[id] = true
	}
	assert.Len(t, seen, total)
}

func TestOutbox_OrderAndReleaseNeverBothHappen(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()

	for range 30 {
		reserved := reservedOrder(t)
		require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, 0))

		var createErr error
		var released bool
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, createErr = orders.Create(ctx, reserved)
		}()
		go func() {
			defer wg.Done()
			_, found, err := messages.Claim(ctx)
			assert.NoError(t, err)
			released = found
		}()
		wg.Wait()

		if released {
			require.ErrorIs(t, createErr, order.ErrReservationExpired)
		} else {
			require.NoError(t, createErr)
		}
		_, err := pool.Exec(ctx, `DELETE FROM outbox`)
		require.NoError(t, err)
	}
}
