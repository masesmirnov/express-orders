package order

import "errors"

var (
	ErrOrderNotFound           = errors.New("order not found")
	ErrInvalidOrder            = errors.New("invalid order")
	ErrInvalidStatus           = errors.New("invalid status")
	ErrInvalidFilter           = errors.New("invalid filter")
	ErrInvalidStatusTransition = errors.New("status transition is not allowed")
	ErrConcurrentUpdate        = errors.New("order was changed by another request")
	ErrForbidden               = errors.New("access denied")
	ErrEmptyCart               = errors.New("cart is empty")
	ErrOutOfStock              = errors.New("not enough stock")
	ErrProductUnavailable      = errors.New("product is no longer available")
	ErrReservationExpired      = errors.New("reservation has expired, repeat the checkout")
	ErrCheckoutUnavailable     = errors.New("checkout is temporarily unavailable")
	ErrDuplicateRequest        = errors.New("request with this idempotency key was already processed")
	ErrInvalidIdempotencyKey   = errors.New("invalid idempotency key")
	ErrInvalidAddress          = errors.New("invalid address")
	ErrAddressNotFound         = errors.New("address not found")
	ErrTooManyAddresses        = errors.New("address book is full")
)
