package memory

import (
	"context"
	"slices"
	"sync"

	"github.com/masesmirnov/express-orders/internal/order"
)

type OrderRepository struct {
	mu     sync.RWMutex
	items  []order.Order
	nextID int64
}

func NewOrderRepository() *OrderRepository {
	return &OrderRepository{
		items:  make([]order.Order, 0),
		nextID: 1,
	}
}

func (r *OrderRepository) Create(_ context.Context, value order.Order) (order.Order, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if value.IdempotencyKey != "" && r.indexOfKey(value.CustomerID, value.IdempotencyKey) >= 0 {
		return order.Order{}, order.ErrDuplicateRequest
	}

	value.ID = r.nextID
	r.nextID++
	r.items = append(r.items, clone(value))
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

	orders := make([]order.Order, 0)
	skipped := 0
	for _, item := range r.items {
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

func (r *OrderRepository) Update(_ context.Context, value order.Order) (order.Order, error) {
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
	return value, nil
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

func clone(value order.Order) order.Order {
	value.Items = slices.Clone(value.Items)
	value.History = slices.Clone(value.History)
	return value
}
