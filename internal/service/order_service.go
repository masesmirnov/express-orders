package service

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
)

type OrderService struct {
	repository order.Repository
	statusMu   sync.Mutex
}

func NewOrderService(repository order.Repository) *OrderService {
	return &OrderService{repository: repository}
}

func (s *OrderService) Create(ctx context.Context, input order.CreateOrderInput) (order.Order, error) {
	created, err := order.New(input.Items, time.Now().UTC())
	if err != nil {
		return order.Order{}, err
	}

	saved, err := s.repository.Create(ctx, created)
	if err != nil {
		return order.Order{}, fmt.Errorf("create order: %w", err)
	}
	return saved, nil
}

func (s *OrderService) GetByID(ctx context.Context, id int64) (order.Order, error) {
	found, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}
	return found, nil
}

func (s *OrderService) List(ctx context.Context) ([]order.Order, error) {
	orders, err := s.repository.List(ctx)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	return orders, nil
}

func (s *OrderService) UpdateStatus(ctx context.Context, id int64, status order.Status) (order.Order, error) {
	s.statusMu.Lock()
	defer s.statusMu.Unlock()

	current, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}
	if err := current.ChangeStatus(status, time.Now().UTC()); err != nil {
		return order.Order{}, err
	}

	updated, err := s.repository.Update(ctx, current)
	if err != nil {
		return order.Order{}, fmt.Errorf("update order %d: %w", id, err)
	}
	return updated, nil
}

func (s *OrderService) History(ctx context.Context, id int64) ([]order.StatusChange, error) {
	found, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get order %d: %w", id, err)
	}
	return found.History, nil
}
