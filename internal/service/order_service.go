package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
)

const statusUpdateAttempts = 3

type OrderService struct {
	repository order.Repository
}

func NewOrderService(repository order.Repository) *OrderService {
	return &OrderService{repository: repository}
}

func (s *OrderService) Create(ctx context.Context, actor order.Actor, input order.CreateOrderInput) (order.Order, error) {
	created, err := order.New(actor.UserID, input.Items, now())
	if err != nil {
		return order.Order{}, err
	}

	saved, err := s.repository.Create(ctx, created)
	if err != nil {
		return order.Order{}, fmt.Errorf("create order: %w", err)
	}
	return saved, nil
}

func (s *OrderService) GetByID(ctx context.Context, actor order.Actor, id int64) (order.Order, error) {
	found, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}
	if !actor.CanSee(found) {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, order.ErrOrderNotFound)
	}
	return found, nil
}

func (s *OrderService) List(ctx context.Context, actor order.Actor, filter order.ListFilter) ([]order.Order, error) {
	if filter.Status != "" && !filter.Status.Valid() {
		return nil, fmt.Errorf("%w: %q", order.ErrInvalidStatus, filter.Status)
	}
	if filter.Limit == 0 {
		filter.Limit = order.DefaultListLimit
	}
	if filter.Limit < 0 || filter.Limit > order.MaxListLimit {
		return nil, fmt.Errorf("%w: limit must be between 1 and %d", order.ErrInvalidFilter, order.MaxListLimit)
	}
	if filter.Offset < 0 {
		return nil, fmt.Errorf("%w: offset must not be negative", order.ErrInvalidFilter)
	}
	if !actor.Operator {
		filter.CustomerID = actor.UserID
	}

	orders, err := s.repository.List(ctx, filter)
	if err != nil {
		return nil, fmt.Errorf("list orders: %w", err)
	}
	return orders, nil
}

func (s *OrderService) UpdateStatus(ctx context.Context, actor order.Actor, id int64, status order.Status) (order.Order, error) {
	if !actor.Operator {
		return order.Order{}, fmt.Errorf("%w: only an operator can change the order status", order.ErrForbidden)
	}

	for attempt := 0; attempt < statusUpdateAttempts; attempt++ {
		current, err := s.repository.GetByID(ctx, id)
		if err != nil {
			return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
		}
		if err := current.ChangeStatus(status, now()); err != nil {
			return order.Order{}, err
		}

		updated, err := s.repository.Update(ctx, current)
		if errors.Is(err, order.ErrConcurrentUpdate) {
			continue
		}
		if err != nil {
			return order.Order{}, fmt.Errorf("update order %d: %w", id, err)
		}
		return updated, nil
	}
	return order.Order{}, fmt.Errorf("update order %d: %w", id, order.ErrConcurrentUpdate)
}

func (s *OrderService) History(ctx context.Context, actor order.Actor, id int64) ([]order.StatusChange, error) {
	found, err := s.GetByID(ctx, actor, id)
	if err != nil {
		return nil, err
	}
	return found.History, nil
}

func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
