package order

import (
	"context"
	"time"
)

// Repository describes the storage operations required by the business layer.
//
// Create stores a new order with its items and the first history record and
// returns it with the assigned ID. When the customer already has an order
// with the same non-empty idempotency key it returns ErrDuplicateRequest.
// An order with a reservation takes over the release scheduled for it: the
// reservation now lives as long as the order, and the scheduled message
// becomes the removal of the order's cart rows that keeps its due time. When
// that release has already started, the order is not stored and Create
// returns ErrReservationExpired.
//
// Create and Update store the event about the change in the same transaction
// as the change itself, so an event exists exactly when the change does.
//
// List returns orders in creation order, or newest first when the filter
// asks for it, without their status history.
//
// Update stores the current status and the last history record. It succeeds
// only if the stored version equals value.Version, otherwise it returns
// ErrConcurrentUpdate. The returned order carries the next version. When the
// order becomes cancelled, the release of its reservation is stored in the
// same transaction.
//
// ScheduleRelease remembers that the reservation must go back to stock after
// the given pause unless an order takes it. DropRelease forgets a release
// that has not started yet.
//
// BoughtCartItems returns the cart rows the customer's orders were made from
// while their removal from the cart is still stored. Such a row must not get
// into another order.
type Repository interface {
	Create(ctx context.Context, value Order) (Order, error)
	GetByID(ctx context.Context, id int64) (Order, error)
	GetByIdempotencyKey(ctx context.Context, customerID int64, key string) (Order, error)
	List(ctx context.Context, filter ListFilter) ([]Order, error)
	Update(ctx context.Context, value Order) (Order, error)
	ScheduleRelease(ctx context.Context, reservationID string, after time.Duration) error
	DropRelease(ctx context.Context, reservationID string) error
	BoughtCartItems(ctx context.Context, customerID int64) ([]CartItem, error)
}

// AddressBook keeps the delivery addresses of customers. Every operation
// works only with the addresses of the given customer. Add returns
// ErrTooManyAddresses when the customer already has MaxAddresses of them.
type AddressBook interface {
	Add(ctx context.Context, customerID int64, value Address) (Address, error)
	Get(ctx context.Context, customerID, id int64) (Address, error)
	List(ctx context.Context, customerID int64) ([]Address, error)
	Delete(ctx context.Context, customerID, id int64) error
}
