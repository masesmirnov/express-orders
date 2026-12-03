package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"
	"time"

	"github.com/masesmirnov/express-orders/internal/cart"
)

type CartRepository struct {
	mu      sync.RWMutex
	carts   map[int64]map[int64]cart.Item
	changed time.Time
}

func NewCartRepository() *CartRepository {
	return &CartRepository{carts: make(map[int64]map[int64]cart.Item)}
}

func (r *CartRepository) Get(_ context.Context, userID int64) ([]cart.Item, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := make([]cart.Item, 0, len(r.carts[userID]))
	for _, item := range r.carts[userID] {
		items = append(items, item)
	}
	slices.SortFunc(items, func(a, b cart.Item) int {
		return cmp.Compare(a.ProductID, b.ProductID)
	})
	return items, nil
}

func (r *CartRepository) Set(_ context.Context, userID int64, item cart.Item) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if r.carts[userID] == nil {
		r.carts[userID] = make(map[int64]cart.Item)
	}
	now := time.Now().Truncate(time.Microsecond)
	if !now.After(r.changed) {
		now = r.changed.Add(time.Microsecond)
	}
	r.changed = now
	item.UpdatedAt = now
	r.carts[userID][item.ProductID] = item
	return nil
}

func (r *CartRepository) Remove(_ context.Context, userID, productID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.carts[userID], productID)
	return nil
}

func (r *CartRepository) RemoveItems(_ context.Context, userID int64, items []cart.Item) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, item := range items {
		if kept, found := r.carts[userID][item.ProductID]; found && kept.UpdatedAt.Equal(item.UpdatedAt) {
			delete(r.carts[userID], item.ProductID)
		}
	}
	return nil
}

func (r *CartRepository) Clear(_ context.Context, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.carts, userID)
	return nil
}
