package catalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
)

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
)

var (
	ErrProductNotFound = errors.New("product not found")
	ErrOutOfStock      = errors.New("not enough stock")
	ErrInvalidItems    = errors.New("invalid stock items")
	ErrInvalidPage     = errors.New("invalid page")
)

type Product struct {
	ID    int64
	Name  string
	Price int64
	Stock int32
}

type StockItem struct {
	ProductID int64
	Quantity  int32
}

type ReservedItem struct {
	ProductID int64
	Name      string
	Price     int64
	Quantity  int32
}

// Repository stores products.
//
// Reserve takes all quantities out of stock in one transaction or changes
// nothing. It returns ErrProductNotFound for an unknown product and
// ErrOutOfStock when a product has less stock than requested. Items come
// sorted by product id and without duplicates.
type Repository interface {
	List(ctx context.Context, limit, offset int) ([]Product, error)
	GetByIDs(ctx context.Context, ids []int64) ([]Product, error)
	Reserve(ctx context.Context, items []StockItem) ([]ReservedItem, error)
	Release(ctx context.Context, items []StockItem) error
}

type Service struct {
	repository Repository
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) ListProducts(ctx context.Context, limit, offset int) ([]Product, error) {
	if limit == 0 {
		limit = DefaultListLimit
	}
	if limit < 0 || limit > MaxListLimit {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", ErrInvalidPage, MaxListLimit)
	}
	if offset < 0 {
		return nil, fmt.Errorf("%w: offset must not be negative", ErrInvalidPage)
	}

	products, err := s.repository.List(ctx, limit, offset)
	if err != nil {
		return nil, fmt.Errorf("list products: %w", err)
	}
	return products, nil
}

func (s *Service) GetProducts(ctx context.Context, ids []int64) ([]Product, error) {
	products, err := s.repository.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("get products: %w", err)
	}
	return products, nil
}

func (s *Service) Reserve(ctx context.Context, items []StockItem) ([]ReservedItem, error) {
	normalized, err := normalize(items)
	if err != nil {
		return nil, err
	}

	reserved, err := s.repository.Reserve(ctx, normalized)
	if err != nil {
		return nil, fmt.Errorf("reserve stock: %w", err)
	}
	return reserved, nil
}

func (s *Service) Release(ctx context.Context, items []StockItem) error {
	normalized, err := normalize(items)
	if err != nil {
		return err
	}

	if err := s.repository.Release(ctx, normalized); err != nil {
		return fmt.Errorf("release stock: %w", err)
	}
	return nil
}

func normalize(items []StockItem) ([]StockItem, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: at least one item is required", ErrInvalidItems)
	}

	quantities := make(map[int64]int32, len(items))
	for _, item := range items {
		if item.ProductID <= 0 {
			return nil, fmt.Errorf("%w: product id must be positive", ErrInvalidItems)
		}
		if item.Quantity <= 0 {
			return nil, fmt.Errorf("%w: quantity of product %d must be greater than zero", ErrInvalidItems, item.ProductID)
		}
		quantities[item.ProductID] += item.Quantity
	}

	normalized := make([]StockItem, 0, len(quantities))
	for productID, quantity := range quantities {
		normalized = append(normalized, StockItem{ProductID: productID, Quantity: quantity})
	}
	slices.SortFunc(normalized, func(a, b StockItem) int {
		return cmp.Compare(a.ProductID, b.ProductID)
	})
	return normalized, nil
}
