//go:build integration

package postgres_test

import (
	"context"
	"encoding/json"
	"math/rand/v2"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/repository/postgres"
	"github.com/masesmirnov/express-orders/internal/telemetry"
)

func claimOne(ctx context.Context, store outbox.Store) (outbox.Message, bool, error) {
	messages, err := store.Claim(ctx, 1)
	if err != nil || len(messages) == 0 {
		return outbox.Message{}, false, err
	}
	return messages[0], true, nil
}

func newOutbox(t *testing.T) (*postgres.OrderRepository, *postgres.OutboxRepository) {
	t.Helper()

	return newRepository(t), postgres.NewOutboxRepository(pool)
}

func queued(t *testing.T, kind string) []string {
	t.Helper()

	rows, err := pool.Query(context.Background(), `SELECT key FROM outbox WHERE kind = $1 ORDER BY id`, kind)
	require.NoError(t, err)
	keys, err := pgx.CollectRows(rows, pgx.RowTo[string])
	require.NoError(t, err)
	return keys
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
	_, found, err := claimOne(ctx, messages)
	require.NoError(t, err)
	assert.False(t, found, "a release must wait for its time")

	require.NoError(t, orders.ScheduleRelease(ctx, reservationID, 0))
	first, found, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, outbox.KindReleaseReservation, first.Kind)
	assert.Equal(t, reservationID, first.Key)
	assert.Equal(t, 1, first.Attempts)

	_, found, err = claimOne(ctx, messages)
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
	second, found, err := claimOne(ctx, messages)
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

	claimed, found, err := claimOne(ctx, messages)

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
		orders, _ := newOutbox(t)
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

		assert.Empty(t, queued(t, outbox.KindReleaseReservation))
	})

	t.Run("order is rejected when the release has started", func(t *testing.T) {
		orders, messages := newOutbox(t)
		reserved := reservedOrder(t)
		require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, 0))
		_, started, err := claimOne(ctx, messages)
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
		assert.Equal(t, []string{second.ReservationID}, queued(t, outbox.KindReleaseReservation))
	})
}

func TestOutbox_OrderTurnsItsReleaseIntoACartRemoval(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	fromCart, err := order.New(1, []order.Item{
		{ProductID: 3, Name: "Молоко 3,2%", Quantity: 2, Price: 8990},
		{ProductID: 8, Name: "Хлеб бородинский", Quantity: 1, Price: 5490},
	}, time.Now().UTC().Truncate(time.Microsecond))
	require.NoError(t, err)
	fromCart.ReservationID = uuid.NewString()
	fromCart.FromCart = []order.CartItem{
		{ProductID: 3, Quantity: 2, UpdatedAt: time.Date(2026, 12, 3, 10, 0, 0, 123456000, time.UTC)},
		{ProductID: 8, Quantity: 1, UpdatedAt: time.Date(2026, 12, 3, 10, 1, 0, 0, time.UTC)},
	}
	require.NoError(t, orders.ScheduleRelease(ctx, fromCart.ReservationID, time.Hour))

	created, err := orders.Create(ctx, fromCart)
	require.NoError(t, err)

	assert.Empty(t, queued(t, outbox.KindReleaseReservation))
	assert.Equal(t, []string{"1"}, queued(t, outbox.KindRemoveFromCart))
	bought, err := orders.BoughtCartItems(ctx, created.CustomerID)
	require.NoError(t, err)
	require.Len(t, bought, 2)
	assert.True(t, bought[0].SameRow(fromCart.FromCart[0]))
	assert.True(t, bought[1].SameRow(fromCart.FromCart[1]))
	another, err := orders.BoughtCartItems(ctx, 2)
	require.NoError(t, err)
	assert.Empty(t, another)

	_, due, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, due, "the event of the new order is due at once")
	_, due, err = claimOne(ctx, messages)
	require.NoError(t, err)
	assert.False(t, due, "the removal waits for the time the release was scheduled for")

	_, err = pool.Exec(ctx, `UPDATE outbox SET available_at = now() WHERE kind = $1`, outbox.KindRemoveFromCart)
	require.NoError(t, err)
	removal, due, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, due)
	var stored order.CartRemoval
	require.NoError(t, json.Unmarshal(removal.Payload, &stored))
	assert.Equal(t, created.CustomerID, stored.CustomerID)
	require.Len(t, stored.Items, 2)
	assert.True(t, stored.Items[0].SameRow(fromCart.FromCart[0]))
}

func TestOutbox_DropRelease(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	waiting, started := uuid.NewString(), uuid.NewString()
	require.NoError(t, orders.ScheduleRelease(ctx, started, 0))
	_, claimed, err := claimOne(ctx, messages)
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
	orders, _ := newOutbox(t)
	ctx := context.Background()
	reserved := reservedOrder(t)
	require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, time.Hour))
	created, err := orders.Create(ctx, reserved)
	require.NoError(t, err)

	processing := created
	require.NoError(t, processing.ChangeStatus(order.StatusProcessing, time.Now().UTC()))
	processing, err = orders.Update(ctx, processing)
	require.NoError(t, err)
	assert.Empty(t, queued(t, outbox.KindReleaseReservation))

	stale := created
	require.NoError(t, stale.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
	_, err = orders.Update(ctx, stale)
	require.ErrorIs(t, err, order.ErrConcurrentUpdate)
	assert.Empty(t, queued(t, outbox.KindReleaseReservation), "a rejected update must not queue a release")
	assert.Len(t, queued(t, outbox.KindOrderEvent), 2, "a rejected update must not store an event")

	require.NoError(t, processing.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
	_, err = orders.Update(ctx, processing)
	require.NoError(t, err)
	assert.Equal(t, []string{reserved.ReservationID}, queued(t, outbox.KindReleaseReservation))

	t.Run("order without a reservation queues nothing", func(t *testing.T) {
		plain, err := orders.Create(ctx, newOrder(t))
		require.NoError(t, err)
		require.NoError(t, plain.ChangeStatus(order.StatusCancelled, time.Now().UTC()))

		_, err = orders.Update(ctx, plain)

		require.NoError(t, err)
		assert.Len(t, queued(t, outbox.KindReleaseReservation), 1)
	})
}

func TestOutbox_OrderEvents(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	decode := func(message outbox.Message) order.Event {
		var event order.Event
		require.NoError(t, json.Unmarshal(message.Payload, &event))
		return event
	}

	created, err := orders.Create(ctx, newOrder(t))
	require.NoError(t, err)
	other, err := orders.Create(ctx, newOrder(t))
	require.NoError(t, err)
	changed := created
	require.NoError(t, changed.ChangeStatus(order.StatusProcessing, time.Now().UTC().Truncate(time.Microsecond)))
	changed, err = orders.Update(ctx, changed)
	require.NoError(t, err)
	assert.Equal(t, []string{"1", "2", "1"}, queued(t, outbox.KindOrderEvent))

	first, found, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, outbox.KindOrderEvent, first.Kind)
	assert.Equal(t, "1", first.Key)
	assert.Equal(t, created.LastEvent(), decode(first))

	second, found, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, other.LastEvent(), decode(second), "events of another order must not wait")

	_, found, err = claimOne(ctx, messages)
	require.NoError(t, err)
	assert.False(t, found, "the next event of an order must wait until the previous one is delivered")

	require.NoError(t, messages.Delete(ctx, first.ID))
	third, found, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, changed.LastEvent(), decode(third))
	assert.Equal(t, order.EventStatusChanged, decode(third).Type)
	assert.Equal(t, 2, decode(third).Version)
}

func TestOutbox_ConcurrentWorkersKeepTheOrderOfEvents(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()

	const total, workers = 10, 4
	for range total {
		created, err := orders.Create(ctx, newOrder(t))
		require.NoError(t, err)
		for _, next := range []order.Status{order.StatusProcessing, order.StatusCompleted} {
			require.NoError(t, created.ChangeStatus(next, time.Now().UTC()))
			created, err = orders.Update(ctx, created)
			require.NoError(t, err)
		}
	}

	var mu sync.Mutex
	versions := map[int64][]int{}
	var delivered atomic.Int32
	deadline := time.Now().Add(10 * time.Second)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for delivered.Load() < total*3 && time.Now().Before(deadline) {
				batch, err := messages.Claim(ctx, 5)
				if !assert.NoError(t, err) {
					return
				}
				for _, message := range batch {
					var event order.Event
					assert.NoError(t, json.Unmarshal(message.Payload, &event))
					mu.Lock()
					versions[event.OrderID] = append(versions[event.OrderID], event.Version)
					mu.Unlock()
					assert.NoError(t, messages.Delete(ctx, message.ID))
					delivered.Add(1)
				}
			}
		}()
	}
	wg.Wait()

	require.EqualValues(t, total*3, delivered.Load(), "the workers did not deliver every event in time")
	require.Len(t, versions, total)
	for id, seen := range versions {
		assert.Equal(t, []int{1, 2, 3}, seen, "events of order %d", id)
	}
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
				batch, err := messages.Claim(ctx, 7)
				if !assert.NoError(t, err) || len(batch) == 0 {
					return
				}
				for _, message := range batch {
					claimed <- message.ID
				}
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

func TestOutbox_BatchHoldsOneMessagePerKey(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()

	first, err := orders.Create(ctx, newOrder(t))
	require.NoError(t, err)
	for _, next := range []order.Status{order.StatusProcessing, order.StatusCompleted} {
		require.NoError(t, first.ChangeStatus(next, time.Now().UTC()))
		first, err = orders.Update(ctx, first)
		require.NoError(t, err)
	}
	_, err = orders.Create(ctx, newOrder(t))
	require.NoError(t, err)
	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), 0))
	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), 0))
	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), time.Hour))

	versions := func(batch []outbox.Message) map[string]int {
		seen := map[string]int{}
		for _, message := range batch {
			if message.Kind != outbox.KindOrderEvent {
				continue
			}
			var event order.Event
			require.NoError(t, json.Unmarshal(message.Payload, &event))
			_, repeated := seen[message.Key]
			require.False(t, repeated, "two events of order %s in one batch", message.Key)
			seen[message.Key] = event.Version
		}
		return seen
	}

	batch, err := messages.Claim(ctx, 100)
	require.NoError(t, err)
	assert.Len(t, batch, 4, "the first event of each order and two due releases")
	assert.Equal(t, map[string]int{"1": 1, "2": 1}, versions(batch))

	hidden, err := messages.Claim(ctx, 100)
	require.NoError(t, err)
	assert.Empty(t, hidden, "later events wait until the first ones are deleted")

	ids := make([]int64, 0, len(batch))
	for _, message := range batch {
		ids = append(ids, message.ID)
	}
	require.NoError(t, messages.Delete(ctx, ids...))

	next, err := messages.Claim(ctx, 100)
	require.NoError(t, err)
	assert.Equal(t, map[string]int{"1": 2}, versions(next))

	limited, err := messages.Claim(ctx, 0)
	require.NoError(t, err)
	assert.Empty(t, limited)
}

func TestOutbox_KeepsTheTraceOfTheRequest(t *testing.T) {
	orders, messages := newOutbox(t)
	const traceparent = "00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01"
	traced := telemetry.ContinueTrace(context.Background(), traceparent)

	reserved := reservedOrder(t)
	require.NoError(t, orders.ScheduleRelease(traced, reserved.ReservationID, time.Hour))
	created, err := orders.Create(traced, reserved)
	require.NoError(t, err)
	require.NoError(t, created.ChangeStatus(order.StatusCancelled, time.Now().UTC()))
	_, err = orders.Update(traced, created)
	require.NoError(t, err)
	_, err = orders.Create(context.Background(), newOrder(t))
	require.NoError(t, err)

	seen := map[string]int{}
	for {
		message, found, err := claimOne(context.Background(), messages)
		require.NoError(t, err)
		if !found {
			break
		}
		seen[message.TraceParent]++
		require.NoError(t, messages.Delete(context.Background(), message.ID))
	}

	assert.Equal(t, map[string]int{traceparent: 3, "": 1}, seen)
}

func TestOutbox_Metrics(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()
	registry := prometheus.NewRegistry()
	postgres.RegisterOutboxMetrics(registry, pool)
	postgres.RegisterPoolMetrics(registry, pool)

	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), time.Hour))
	require.NoError(t, orders.ScheduleRelease(ctx, uuid.NewString(), 0))
	_, claimed, err := claimOne(ctx, messages)
	require.NoError(t, err)
	require.True(t, claimed)
	_, err = orders.Create(ctx, newOrder(t))
	require.NoError(t, err)
	_, err = orders.Create(ctx, newOrder(t))
	require.NoError(t, err)

	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
		# HELP outbox_messages Messages in the outbox by kind and state: scheduled for later, due now, retrying after a failure.
		# TYPE outbox_messages gauge
		outbox_messages{kind="order_event",state="due"} 2
		outbox_messages{kind="order_event",state="retrying"} 0
		outbox_messages{kind="order_event",state="scheduled"} 0
		outbox_messages{kind="release_reservation",state="due"} 0
		outbox_messages{kind="release_reservation",state="retrying"} 1
		outbox_messages{kind="release_reservation",state="scheduled"} 1
		outbox_messages{kind="remove_from_cart",state="due"} 0
		outbox_messages{kind="remove_from_cart",state="retrying"} 0
		outbox_messages{kind="remove_from_cart",state="scheduled"} 0
		# HELP outbox_max_attempts The largest number of delivery attempts among messages of the kind, zero for an empty queue.
		# TYPE outbox_max_attempts gauge
		outbox_max_attempts{kind="order_event"} 0
		outbox_max_attempts{kind="release_reservation"} 1
		outbox_max_attempts{kind="remove_from_cart"} 0
	`), "outbox_messages", "outbox_max_attempts"))

	_, err = pool.Exec(ctx, `UPDATE outbox SET available_at = now() - interval '90 seconds' WHERE kind = $1`, outbox.KindOrderEvent)
	require.NoError(t, err)
	families, err := registry.Gather()
	require.NoError(t, err)
	ages := map[string]float64{}
	var maxConnections float64
	for _, family := range families {
		for _, metric := range family.GetMetric() {
			switch family.GetName() {
			case "outbox_oldest_due_message_age_seconds":
				ages[metric.GetLabel()[0].GetValue()] = metric.GetGauge().GetValue()
			case "db_pool_max_connections":
				maxConnections = metric.GetGauge().GetValue()
			}
		}
	}
	assert.InDelta(t, 90, ages[outbox.KindOrderEvent], 5)
	assert.Zero(t, ages[outbox.KindReleaseReservation])
	assert.Equal(t, float64(10), maxConnections)
}

func TestOutbox_OrderAndReleaseNeverBothHappen(t *testing.T) {
	orders, messages := newOutbox(t)
	ctx := context.Background()

	outcomes := map[bool]int{}
	for range 100 {
		reserved := reservedOrder(t)
		require.NoError(t, orders.ScheduleRelease(ctx, reserved.ReservationID, 0))

		var createErr error
		var released bool
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(2)
		go func() {
			defer wg.Done()
			<-start
			_, createErr = orders.Create(ctx, reserved)
		}()
		go func() {
			defer wg.Done()
			<-start
			time.Sleep(time.Duration(rand.IntN(3000)) * time.Microsecond)
			message, found, err := claimOne(ctx, messages)
			assert.NoError(t, err)
			released = found && message.Kind == outbox.KindReleaseReservation
		}()
		close(start)
		wg.Wait()

		if released {
			require.ErrorIs(t, createErr, order.ErrReservationExpired)
		} else {
			require.NoError(t, createErr)
		}
		outcomes[released]++
		_, err := pool.Exec(ctx, `DELETE FROM outbox`)
		require.NoError(t, err)
	}

	assert.Positive(t, outcomes[true], "the release never won the race")
	assert.Positive(t, outcomes[false], "the order never won the race")
}
