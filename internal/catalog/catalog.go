package catalog

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"

	"github.com/google/uuid"
)

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
	MaxItems         = 200
)

var (
	ErrProductNotFound     = errors.New("product not found")
	ErrOutOfStock          = errors.New("not enough stock")
	ErrInvalidItems        = errors.New("invalid stock items")
	ErrInvalidPage         = errors.New("invalid page")
	ErrInvalidReservation  = errors.New("invalid reservation id")
	ErrReservationReleased = errors.New("reservation was already released")
)

type Product struct {
	ID       int64
	Name     string
	Price    int64
	Stock    int32
	Category string
	Image    string
	Weight   string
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

// Repository stores products and reservations.
//
// Reserve takes all quantities out of stock in one transaction or changes
// nothing. It returns ErrProductNotFound for an unknown product and
// ErrOutOfStock when a product has less stock than requested. A repeat with a
// known reservation id returns the stored items without touching the stock,
// or ErrReservationReleased when that reservation was released. Items come
// sorted by product id and without duplicates.
//
// Release returns the reserved quantities to stock once. Releasing an unknown
// reservation records it as released, so it cannot be made afterwards.
//
// Both calls change products in the order of their ids, so two transactions
// over the same products never wait for each other in a circle. A product row
// stays locked until the transaction commits, so the statements that touch
// products go to the database in one round trip.
type Repository interface {
	List(ctx context.Context, limit, offset int) ([]Product, error)
	GetByIDs(ctx context.Context, ids []int64) ([]Product, error)
	Reserve(ctx context.Context, reservationID string, items []StockItem) ([]ReservedItem, error)
	Release(ctx context.Context, reservationID string) error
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
	if len(ids) > MaxItems {
		return nil, fmt.Errorf("%w: at most %d product ids", ErrInvalidItems, MaxItems)
	}

	products, err := s.repository.GetByIDs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("get products: %w", err)
	}
	return products, nil
}

func (s *Service) Reserve(ctx context.Context, reservationID string, items []StockItem) ([]ReservedItem, error) {
	if err := validateReservationID(reservationID); err != nil {
		return nil, err
	}
	normalized, err := normalize(items)
	if err != nil {
		return nil, err
	}

	reserved, err := s.repository.Reserve(ctx, reservationID, normalized)
	if err != nil {
		return nil, fmt.Errorf("reserve stock: %w", err)
	}
	return reserved, nil
}

func (s *Service) Release(ctx context.Context, reservationID string) error {
	if err := validateReservationID(reservationID); err != nil {
		return err
	}

	if err := s.repository.Release(ctx, reservationID); err != nil {
		return fmt.Errorf("release stock: %w", err)
	}
	return nil
}

func validateReservationID(reservationID string) error {
	if _, err := uuid.Parse(reservationID); err != nil {
		return fmt.Errorf("%w: must be a UUID", ErrInvalidReservation)
	}
	return nil
}

func normalize(items []StockItem) ([]StockItem, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("%w: at least one item is required", ErrInvalidItems)
	}
	if len(items) > MaxItems {
		return nil, fmt.Errorf("%w: at most %d items", ErrInvalidItems, MaxItems)
	}

	quantities := make(map[int64]int64, len(items))
	for _, item := range items {
		if item.ProductID <= 0 {
			return nil, fmt.Errorf("%w: product id must be positive", ErrInvalidItems)
		}
		if item.Quantity <= 0 {
			return nil, fmt.Errorf("%w: quantity of product %d must be greater than zero", ErrInvalidItems, item.ProductID)
		}
		quantities[item.ProductID] += int64(item.Quantity)
		if quantities[item.ProductID] > math.MaxInt32 {
			return nil, fmt.Errorf("%w: total quantity of product %d must be at most %d", ErrInvalidItems, item.ProductID, math.MaxInt32)
		}
	}

	normalized := make([]StockItem, 0, len(quantities))
	for productID, quantity := range quantities {
		normalized = append(normalized, StockItem{ProductID: productID, Quantity: int32(quantity)})
	}
	slices.SortFunc(normalized, func(a, b StockItem) int {
		return cmp.Compare(a.ProductID, b.ProductID)
	})
	return normalized, nil
}
