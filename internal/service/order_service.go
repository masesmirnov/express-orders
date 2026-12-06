package service

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	statusUpdateAttempts = 3
	cleanupTimeout       = 3 * time.Second
)

// Cart gives access to the customer's cart kept by the cart service. Remove
// takes out only the rows that have not changed since they were read, so it
// is safe to repeat.
type Cart interface {
	Items(ctx context.Context, userID int64) ([]order.CartItem, error)
	Remove(ctx context.Context, userID int64, items []order.CartItem) error
}

// Stock reserves products in the catalog service. Reserve returns order items
// with the names and prices fixed at the moment of reservation.
type Stock interface {
	Reserve(ctx context.Context, reservationID string, items []order.StockItem) ([]order.Item, error)
}

// Checkout holds what the order service needs to turn a cart into an order.
// A reservation that no order has taken within ReservationTTL goes back to
// stock.
type Checkout struct {
	Cart           Cart
	Stock          Stock
	Addresses      order.AddressBook
	ReservationTTL time.Duration
	Logger         *slog.Logger
}

// RemoveFromCart delivers a stored cart removal: it takes the rows an order
// was made from out of the cart.
func (c *Checkout) RemoveFromCart(ctx context.Context, payload []byte) error {
	var removal order.CartRemoval
	if err := json.Unmarshal(payload, &removal); err != nil {
		return fmt.Errorf("decode cart removal: %w", err)
	}
	return c.Cart.Remove(ctx, removal.CustomerID, removal.Items)
}

type OrderService struct {
	repository order.Repository
	checkout   *Checkout
}

func NewOrderService(repository order.Repository, checkout *Checkout) *OrderService {
	return &OrderService{repository: repository, checkout: checkout}
}

func (s *OrderService) Create(ctx context.Context, actor order.Actor, input order.CreateOrderInput) (order.Order, error) {
	found, replayed, err := s.findByKey(ctx, actor, input.IdempotencyKey)
	if err != nil || replayed {
		return found, err
	}

	items := make([]order.Item, 0, len(input.Items))
	for _, item := range input.Items {
		items = append(items, order.Item{Name: item.Name, Quantity: item.Quantity, Price: item.Price})
	}
	fresh, err := order.New(actor.UserID, items, now())
	if err != nil {
		return order.Order{}, err
	}
	fresh.IdempotencyKey = input.IdempotencyKey

	saved, _, err := s.save(ctx, fresh)
	return saved, err
}

func (s *OrderService) Checkout(ctx context.Context, actor order.Actor, input order.CheckoutInput) (order.Order, error) {
	if s.checkout == nil {
		return order.Order{}, order.ErrCheckoutUnavailable
	}
	idempotencyKey := input.IdempotencyKey
	found, replayed, err := s.findByKey(ctx, actor, idempotencyKey)
	if err != nil || replayed {
		return found, err
	}
	delivery, err := s.delivery(ctx, actor, input)
	if err != nil {
		return order.Order{}, err
	}

	inCart, err := s.checkout.Cart.Items(ctx, actor.UserID)
	if err != nil {
		return order.Order{}, fmt.Errorf("get cart: %w", err)
	}
	if len(inCart) == 0 {
		return s.emptyCart(ctx, actor, idempotencyKey)
	}
	bought, err := s.repository.BoughtCartItems(ctx, actor.UserID)
	if err != nil {
		return order.Order{}, fmt.Errorf("find bought cart items: %w", err)
	}
	fromCart := slices.DeleteFunc(inCart, func(item order.CartItem) bool {
		return slices.ContainsFunc(bought, item.SameRow)
	})
	if len(fromCart) == 0 {
		return s.emptyCart(ctx, actor, idempotencyKey)
	}
	if len(fromCart) > order.MaxItems {
		return order.Order{}, fmt.Errorf("%w: order must contain at most %d items", order.ErrInvalidOrder, order.MaxItems)
	}
	wanted := make([]order.StockItem, 0, len(fromCart))
	for _, item := range fromCart {
		wanted = append(wanted, order.StockItem{ProductID: item.ProductID, Quantity: item.Quantity})
	}

	generated, err := uuid.NewV7()
	if err != nil {
		return order.Order{}, fmt.Errorf("generate reservation id: %w", err)
	}
	reservationID := generated.String()

	if err := s.repository.ScheduleRelease(ctx, reservationID, s.checkout.ReservationTTL); err != nil {
		return order.Order{}, fmt.Errorf("schedule reservation release: %w", err)
	}
	reserved, err := s.checkout.Stock.Reserve(ctx, reservationID, wanted)
	if err != nil {
		if errors.Is(err, order.ErrOutOfStock) || errors.Is(err, order.ErrProductUnavailable) {
			s.dropRelease(ctx, reservationID)
		}
		return order.Order{}, fmt.Errorf("reserve stock: %w", err)
	}

	fresh, err := order.New(actor.UserID, reserved, now())
	if err != nil {
		return order.Order{}, err
	}
	fresh.DeliveryPrice = order.DeliveryPrice(fresh.TotalPrice)
	fresh.Delivery = delivery
	fresh.IdempotencyKey = idempotencyKey
	fresh.ReservationID = reservationID
	fresh.FromCart = fromCart

	saved, created, err := s.save(ctx, fresh)
	if err != nil || !created {
		return saved, err
	}

	s.removeFromCart(ctx, saved)
	return saved, nil
}

func (s *OrderService) GetByID(ctx context.Context, actor order.Actor, id int64) (order.Order, error) {
	found, err := s.repository.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
	}
	if !actor.CanSee(&found) {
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
	if !actor.Operator && status != order.StatusCancelled {
		return order.Order{}, fmt.Errorf("%w: a customer can only cancel the order", order.ErrForbidden)
	}

	for range statusUpdateAttempts {
		current, err := s.repository.GetByID(ctx, id)
		if err != nil {
			return order.Order{}, fmt.Errorf("get order %d: %w", id, err)
		}
		if !actor.CanSee(&current) {
			return order.Order{}, fmt.Errorf("get order %d: %w", id, order.ErrOrderNotFound)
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

func (s *OrderService) findByKey(ctx context.Context, actor order.Actor, key string) (found order.Order, replayed bool, err error) {
	if key == "" {
		return order.Order{}, false, nil
	}
	if len(key) > order.MaxIdempotencyKeyLength {
		return order.Order{}, false, fmt.Errorf("%w: at most %d bytes", order.ErrInvalidIdempotencyKey, order.MaxIdempotencyKeyLength)
	}
	if !utf8.ValidString(key) {
		return order.Order{}, false, fmt.Errorf("%w: must be valid UTF-8", order.ErrInvalidIdempotencyKey)
	}

	stored, err := s.repository.GetByIdempotencyKey(ctx, actor.UserID, key)
	if errors.Is(err, order.ErrOrderNotFound) {
		return order.Order{}, false, nil
	}
	if err != nil {
		return order.Order{}, false, fmt.Errorf("find order by idempotency key: %w", err)
	}
	return stored, true, nil
}

func (s *OrderService) delivery(ctx context.Context, actor order.Actor, input order.CheckoutInput) (order.Delivery, error) {
	comment := strings.TrimSpace(input.Comment)
	if utf8.RuneCountInString(comment) > order.MaxCommentLength {
		return order.Delivery{}, fmt.Errorf("%w: comment must be at most %d characters long", order.ErrInvalidOrder, order.MaxCommentLength)
	}
	if !utf8.ValidString(comment) {
		return order.Delivery{}, fmt.Errorf("%w: comment must be valid UTF-8", order.ErrInvalidOrder)
	}
	if input.AddressID == 0 {
		return order.Delivery{Comment: comment}, nil
	}
	address, err := s.checkout.Addresses.Get(ctx, actor.UserID, input.AddressID)
	if err != nil {
		return order.Delivery{}, fmt.Errorf("get address %d: %w", input.AddressID, err)
	}
	return order.Delivery{Address: address.Line, Entrance: address.Entrance, Floor: address.Floor, Comment: comment}, nil
}

func (s *OrderService) emptyCart(ctx context.Context, actor order.Actor, key string) (order.Order, error) {
	found, replayed, err := s.findByKey(ctx, actor, key)
	if err != nil || replayed {
		return found, err
	}
	return order.Order{}, order.ErrEmptyCart
}

func (s *OrderService) save(ctx context.Context, fresh order.Order) (saved order.Order, created bool, err error) {
	stored, err := s.repository.Create(ctx, fresh)
	if errors.Is(err, order.ErrDuplicateRequest) {
		existing, err := s.repository.GetByIdempotencyKey(ctx, fresh.CustomerID, fresh.IdempotencyKey)
		if err != nil {
			return order.Order{}, false, fmt.Errorf("find order by idempotency key: %w", err)
		}
		return existing, false, nil
	}
	if err != nil {
		return order.Order{}, false, fmt.Errorf("create order: %w", err)
	}
	return stored, true, nil
}

func (s *OrderService) dropRelease(ctx context.Context, reservationID string) {
	dropCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	if err := s.repository.DropRelease(dropCtx, reservationID); err != nil {
		s.checkout.Logger.WarnContext(ctx, "scheduled release was not dropped",
			slog.String("reservation_id", reservationID),
			slog.String("error", err.Error()),
		)
	}
}

func (s *OrderService) removeFromCart(ctx context.Context, saved order.Order) {
	removeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupTimeout)
	defer cancel()

	if err := s.checkout.Cart.Remove(removeCtx, saved.CustomerID, saved.FromCart); err != nil {
		s.checkout.Logger.WarnContext(ctx, "bought items are still in the cart and will be removed later",
			slog.Int64("order_id", saved.ID),
			slog.String("error", err.Error()),
		)
	}
}

func now() time.Time {
	return time.Now().UTC().Truncate(time.Microsecond)
}
