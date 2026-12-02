package service

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/masesmirnov/express-orders/internal/order"
)

const statusUpdateAttempts = 3

// Cart gives access to the customer's cart kept by the cart service.
type Cart interface {
	Items(ctx context.Context, userID int64) ([]order.StockItem, error)
	Clear(ctx context.Context, userID int64) error
}

// Stock reserves products in the catalog service. Reserve returns order items
// with the names and prices fixed at the moment of reservation.
type Stock interface {
	Reserve(ctx context.Context, items []order.StockItem) ([]order.Item, error)
	Release(ctx context.Context, items []order.StockItem) error
}

// Checkout holds what the order service needs to turn a cart into an order.
type Checkout struct {
	Cart   Cart
	Stock  Stock
	Logger *slog.Logger
}

type OrderService struct {
	repository order.Repository
	checkout   *Checkout
}

func NewOrderService(repository order.Repository, checkout *Checkout) *OrderService {
	return &OrderService{repository: repository, checkout: checkout}
}

func (s *OrderService) Create(ctx context.Context, actor order.Actor, input order.CreateOrderInput) (order.Order, error) {
	return s.create(ctx, actor, input.Items)
}

func (s *OrderService) Checkout(ctx context.Context, actor order.Actor) (order.Order, error) {
	if s.checkout == nil {
		return order.Order{}, order.ErrCheckoutUnavailable
	}

	wanted, err := s.checkout.Cart.Items(ctx, actor.UserID)
	if err != nil {
		return order.Order{}, fmt.Errorf("get cart: %w", err)
	}
	if len(wanted) == 0 {
		return order.Order{}, order.ErrEmptyCart
	}

	reserved, err := s.checkout.Stock.Reserve(ctx, wanted)
	if err != nil {
		return order.Order{}, fmt.Errorf("reserve stock: %w", err)
	}

	saved, err := s.create(ctx, actor, reserved)
	if err != nil {
		s.release(ctx, wanted, "order was not created")
		return order.Order{}, err
	}

	if err := s.checkout.Cart.Clear(ctx, actor.UserID); err != nil {
		s.checkout.Logger.WarnContext(ctx, "cart was not cleared after checkout",
			slog.Int64("order_id", saved.ID),
			slog.String("error", err.Error()),
		)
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

		if reserved := updated.Reserved(); status == order.StatusCancelled && s.checkout != nil && len(reserved) > 0 {
			s.release(ctx, reserved, "order was cancelled")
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

func (s *OrderService) create(ctx context.Context, actor order.Actor, items []order.Item) (order.Order, error) {
	created, err := order.New(actor.UserID, items, now())
	if err != nil {
		return order.Order{}, err
	}

	saved, err := s.repository.Create(ctx, created)
	if err != nil {
		return order.Order{}, fmt.Errorf("create order: %w", err)
	}
	return saved, nil
}

// release returns stock to the catalog. The request context may already be
// cancelled, so the call gets its own short deadline.
func (s *OrderService) release(ctx context.Context, items []order.StockItem, reason string) {
	releaseCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
	defer cancel()

	if err := s.checkout.Stock.Release(releaseCtx, items); err != nil {
		s.checkout.Logger.ErrorContext(ctx, "stock was not released",
			slog.String("reason", reason),
			slog.Any("items", items),
			slog.String("error", err.Error()),
		)
	}
}

func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
