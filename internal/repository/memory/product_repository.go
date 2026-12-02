package memory

import (
	"cmp"
	"context"
	"slices"
	"sync"

	"github.com/masesmirnov/express-orders/internal/catalog"
)

type ProductRepository struct {
	mu       sync.RWMutex
	products map[int64]catalog.Product
}

func NewProductRepository(products ...catalog.Product) *ProductRepository {
	repository := &ProductRepository{products: make(map[int64]catalog.Product, len(products))}
	for _, product := range products {
		repository.products[product.ID] = product
	}
	return repository
}

func (r *ProductRepository) List(_ context.Context, limit, offset int) ([]catalog.Product, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	products := make([]catalog.Product, 0, len(r.products))
	for _, product := range r.products {
		products = append(products, product)
	}
	slices.SortFunc(products, func(a, b catalog.Product) int {
		return cmp.Compare(a.ID, b.ID)
	})

	if offset >= len(products) {
		return []catalog.Product{}, nil
	}
	return products[offset:min(offset+limit, len(products))], nil
}

func (r *ProductRepository) GetByIDs(_ context.Context, ids []int64) ([]catalog.Product, error) {
	r.mu.RLock()
	defer r.mu.RUnlock()

	products := make([]catalog.Product, 0, len(ids))
	for _, id := range ids {
		if product, found := r.products[id]; found {
			products = append(products, product)
		}
	}
	return products, nil
}

func (r *ProductRepository) Reserve(_ context.Context, items []catalog.StockItem) ([]catalog.ReservedItem, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	reserved := make([]catalog.ReservedItem, 0, len(items))
	for _, item := range items {
		product, found := r.products[item.ProductID]
		if !found {
			return nil, catalog.ErrProductNotFound
		}
		if product.Stock < item.Quantity {
			return nil, catalog.ErrOutOfStock
		}
		reserved = append(reserved, catalog.ReservedItem{
			ProductID: product.ID,
			Name:      product.Name,
			Price:     product.Price,
			Quantity:  item.Quantity,
		})
	}

	for _, item := range items {
		product := r.products[item.ProductID]
		product.Stock -= item.Quantity
		r.products[item.ProductID] = product
	}
	return reserved, nil
}

func (r *ProductRepository) Release(_ context.Context, items []catalog.StockItem) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	for _, item := range items {
		product, found := r.products[item.ProductID]
		if !found {
			return catalog.ErrProductNotFound
		}
		product.Stock += item.Quantity
		r.products[item.ProductID] = product
	}
	return nil
}
