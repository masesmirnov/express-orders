package memory

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/telemetry"
)

type message struct {
	outbox.Message
	availableAt time.Time
	claimed     bool
}

type OrderRepository struct {
	mu            sync.RWMutex
	items         []order.Order
	nextID        int64
	messages      []message
	nextMessageID int64
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{
		items:         make([]order.Order, 0),
		nextID:        1,
		nextMessageID: 1,
	}
}

func (r *OrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if value.IdempotencyKey != "" && r.indexOfKey(value.CustomerID, value.IdempotencyKey) >= 0 {
		return order.Order{}, order.ErrDuplicateRequest
	}
	if value.ReservationID != "" {
		scheduled := r.indexOfRelease(value.ReservationID)
		if scheduled < 0 {
			return order.Order{}, order.ErrReservationExpired
		}
		bought, err := json.Marshal(value.CartRemoval())
		if err != nil {
			return order.Order{}, fmt.Errorf("encode cart removal: %w", err)
		}
		r.messages[scheduled].Kind = outbox.KindRemoveFromCart
		r.messages[scheduled].Key = strconv.FormatInt(value.CustomerID, 10)
		r.messages[scheduled].Payload = bought
	}

	value.ID = r.nextID
	r.nextID++
	r.items = append(r.items, clone(value))
	r.addEvent(ctx, value)
	return value, nil
}

func (r *OrderRepository) GetByIdempotencyKey(_ context.Context, customerID int64, key string) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	index := r.indexOfKey(customerID, key)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	return clone(r.items[index]), nil
}

func (r *OrderRepository) GetByID(_ context.Context, id int64) (order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	index := r.indexOf(id)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	return clone(r.items[index]), nil
}

func (r *OrderRepository) List(_ context.Context, filter order.ListFilter) ([]order.Order, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := r.items
	if filter.NewestFirst {
		items = slices.Clone(r.items)
		slices.Reverse(items)
	}

	orders := make([]order.Order, 0)
	skipped := 0
	for _, item := range items {
		if filter.Status != "" && item.Status != filter.Status {
			continue
		}
		if filter.CustomerID != 0 && item.CustomerID != filter.CustomerID {
			continue
		}
		if skipped < filter.Offset {
			skipped++
			continue
		}
		if len(orders) == filter.Limit {
			break
		}

		found := clone(item)
		found.History = nil
		orders = append(orders, found)
	}
	return orders, nil
}

func (r *OrderRepository) Update(ctx context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	index := r.indexOf(value.ID)
	if index < 0 {
		return order.Order{}, order.ErrOrderNotFound
	}
	if r.items[index].Version != value.Version {
		return order.Order{}, order.ErrConcurrentUpdate
	}

	value.Version++
	r.items[index] = clone(value)
	r.addEvent(ctx, value)
	if value.Status == order.StatusCancelled && value.ReservationID != "" {
		r.addRelease(ctx, value.ReservationID, 0)
	}
	return value, nil
}

func (r *OrderRepository) ScheduleRelease(ctx context.Context, reservationID string, after time.Duration) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.addRelease(ctx, reservationID, after)
	return nil
}

func (r *OrderRepository) DropRelease(_ context.Context, reservationID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if scheduled := r.indexOfRelease(reservationID); scheduled >= 0 {
		r.messages = slices.Delete(r.messages, scheduled, scheduled+1)
	}
	return nil
}

func (r *OrderRepository) BoughtCartItems(_ context.Context, customerID int64) ([]order.CartItem, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	var bought []order.CartItem
	for _, item := range r.messages {
		if item.Kind != outbox.KindRemoveFromCart || item.Key != strconv.FormatInt(customerID, 10) {
			continue
		}
		var removal order.CartRemoval
		if err := json.Unmarshal(item.Payload, &removal); err != nil {
			return nil, fmt.Errorf("decode cart removal: %w", err)
		}
		bought = append(bought, removal.Items...)
	}
	return bought, nil
}

func (r *OrderRepository) Claim(_ context.Context, limit int) ([]outbox.Message, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	now := time.Now()
	var claimed []outbox.Message
	for i := range r.messages {
		if len(claimed) == limit {
			break
		}
		next := &r.messages[i]
		if next.claimed || next.availableAt.After(now) {
			continue
		}
		next.claimed = true
		next.Attempts++
		claimed = append(claimed, next.Message)
	}
	return claimed, nil
}

func (r *OrderRepository) Delete(_ context.Context, ids ...int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	r.messages = slices.DeleteFunc(r.messages, func(item message) bool {
		return slices.Contains(ids, item.ID)
	})
	return nil
}

func (r *OrderRepository) addRelease(ctx context.Context, reservationID string, after time.Duration) {
	r.addMessage(ctx, outbox.Message{Kind: outbox.KindReleaseReservation, Key: reservationID}, after)
}

func (r *OrderRepository) addEvent(ctx context.Context, value order.Order) {
	payload, err := json.Marshal(value.LastEvent())
	if err != nil {
		panic(err)
	}
	r.addMessage(ctx, outbox.Message{Kind: outbox.KindOrderEvent, Key: strconv.FormatInt(value.ID, 10), Payload: payload}, 0)
}

func (r *OrderRepository) addMessage(ctx context.Context, added outbox.Message, after time.Duration) {
	added.TraceParent = telemetry.TraceParent(ctx)
	added.ID = r.nextMessageID
	r.nextMessageID++
	r.messages = append(r.messages, message{Message: added, availableAt: time.Now().Add(after)})
}

func (r *OrderRepository) indexOf(id int64) int {
	return slices.IndexFunc(r.items, func(item order.Order) bool {
		return item.ID == id
	})
}

func (r *OrderRepository) indexOfKey(customerID int64, key string) int {
	return slices.IndexFunc(r.items, func(item order.Order) bool {
		return item.CustomerID == customerID && item.IdempotencyKey == key
	})
}

func (r *OrderRepository) indexOfRelease(reservationID string) int {
	return slices.IndexFunc(r.messages, func(item message) bool {
		return item.Kind == outbox.KindReleaseReservation && item.Key == reservationID && item.Attempts == 0
	})
}

func clone(value order.Order) order.Order {
	value.Items = slices.Clone(value.Items)
	value.History = slices.Clone(value.History)
	return value
}
