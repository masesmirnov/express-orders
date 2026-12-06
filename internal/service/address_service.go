package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/masesmirnov/express-orders/internal/order"
)

type AddressService struct {
	book order.AddressBook
}

func NewAddressService(book order.AddressBook) *AddressService {
	return &AddressService{book: book}
}

func (s *AddressService) Add(ctx context.Context, actor order.Actor, value order.Address) (order.Address, error) {
	value.Label = strings.TrimSpace(value.Label)
	value.Line = strings.TrimSpace(value.Line)
	value.Entrance = strings.TrimSpace(value.Entrance)
	value.Floor = strings.TrimSpace(value.Floor)
	if err := value.Validate(); err != nil {
		return order.Address{}, err
	}

	added, err := s.book.Add(ctx, actor.UserID, value)
	if err != nil {
		return order.Address{}, fmt.Errorf("add address: %w", err)
	}
	return added, nil
}

func (s *AddressService) List(ctx context.Context, actor order.Actor) ([]order.Address, error) {
	addresses, err := s.book.List(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("list addresses: %w", err)
	}
	return addresses, nil
}

func (s *AddressService) Delete(ctx context.Context, actor order.Actor, id int64) error {
	if err := s.book.Delete(ctx, actor.UserID, id); err != nil {
		return fmt.Errorf("delete address %d: %w", id, err)
	}
	return nil
}
