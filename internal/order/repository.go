package order

import "context"

// Repository describes the storage operations required by the business layer.
//
// Create stores a new order with its items and the first history record and
// returns it with the assigned ID. When the customer already has an order
// with the same non-empty idempotency key it returns ErrDuplicateRequest.
//
// List returns orders in creation order without their status history.
//
// Update stores the current status and the last history record. It succeeds
// only if the stored version equals value.Version, otherwise it returns
// ErrConcurrentUpdate. The returned order carries the next version.
type Repository interface {
	Create(ctx context.Context, value Order) (Order, error)
	GetByID(ctx context.Context, id int64) (Order, error)
	GetByIdempotencyKey(ctx context.Context, customerID int64, key string) (Order, error)
	List(ctx context.Context, filter ListFilter) ([]Order, error)
	Update(ctx context.Context, value Order) (Order, error)
}
