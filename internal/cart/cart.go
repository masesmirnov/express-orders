package cart

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const (
	MaxQuantity    = 99
	MaxRemoveItems = 100
)

var ErrInvalidItem = errors.New("invalid cart item")

type Item struct {
	ProductID int64
	Quantity  int32
	UpdatedAt time.Time
}

// Repository stores carts. Get returns items ordered by product id,
// Set inserts the item or replaces its quantity and stamps the change.
// RemoveItems removes only the items that were not changed after their
// UpdatedAt.
type Repository interface {
	Get(ctx context.Context, userID int64) ([]Item, error)
	Set(ctx context.Context, userID int64, item Item) error
	Remove(ctx context.Context, userID, productID int64) error
	RemoveItems(ctx context.Context, userID int64, items []Item) error
	Clear(ctx context.Context, userID int64) error
}

type Service struct {
	repository Repository
}

func NewService(repository Repository) *Service {
	return &Service{repository: repository}
}

func (s *Service) Get(ctx context.Context, userID int64) ([]Item, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id must be positive", ErrInvalidItem)
	}

	items, err := s.repository.Get(ctx, userID)
	if err != nil {
		return nil, fmt.Errorf("get cart: %w", err)
	}
	return items, nil
}

func (s *Service) SetItem(ctx context.Context, userID int64, item Item) ([]Item, error) {
	if userID <= 0 {
		return nil, fmt.Errorf("%w: user id must be positive", ErrInvalidItem)
	}
	if item.ProductID <= 0 {
		return nil, fmt.Errorf("%w: product id must be positive", ErrInvalidItem)
	}
	if item.Quantity < 0 || item.Quantity > MaxQuantity {
		return nil, fmt.Errorf("%w: quantity must be between 0 and %d", ErrInvalidItem, MaxQuantity)
	}

	var err error
	if item.Quantity == 0 {
		err = s.repository.Remove(ctx, userID, item.ProductID)
	} else {
		err = s.repository.Set(ctx, userID, item)
	}
	if err != nil {
		return nil, fmt.Errorf("change cart: %w", err)
	}
	return s.Get(ctx, userID)
}

func (s *Service) RemoveItems(ctx context.Context, userID int64, items []Item) error {
	if userID <= 0 {
		return fmt.Errorf("%w: user id must be positive", ErrInvalidItem)
	}
	if len(items) > MaxRemoveItems {
		return fmt.Errorf("%w: at most %d items can be removed at once", ErrInvalidItem, MaxRemoveItems)
	}
	for _, item := range items {
		if item.ProductID <= 0 {
			return fmt.Errorf("%w: product id must be positive", ErrInvalidItem)
		}
	}
	if err := s.repository.RemoveItems(ctx, userID, items); err != nil {
		return fmt.Errorf("remove cart items: %w", err)
	}
	return nil
}

func (s *Service) Clear(ctx context.Context, userID int64) error {
	if userID <= 0 {
		return fmt.Errorf("%w: user id must be positive", ErrInvalidItem)
	}

	if err := s.repository.Clear(ctx, userID); err != nil {
		return fmt.Errorf("clear cart: %w", err)
	}
	return nil
}
