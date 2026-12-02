package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/masesmirnov/express-orders/internal/cart"
)

type CartRepository struct {
	mu    sync.RWMutex
	carts map[int64]map[int64]int32
}

func NewCartRepository() *CartRepository {
	return &CartRepository{carts: make(map[int64]map[int64]int32)}
}

func (r *CartRepository) Get(_ context.Context, userID int64) ([]cart.Item, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	items := make([]cart.Item, 0, len(r.carts[userID]))
	for productID, quantity := range r.carts[userID] {
		items = append(items, cart.Item{ProductID: productID, Quantity: quantity})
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
		r.carts[userID] = make(map[int64]int32)
	}
	r.carts[userID][item.ProductID] = item.Quantity
	return nil
}

func (r *CartRepository) Remove(_ context.Context, userID, productID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.carts[userID], productID)
	return nil
}

func (r *CartRepository) Clear(_ context.Context, userID int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	delete(r.carts, userID)
	return nil
}
