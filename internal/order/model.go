package order

import (
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

type Status string

const (
	StatusNew        Status = "new"
	StatusProcessing Status = "processing"
	StatusCompleted  Status = "completed"
	StatusCancelled  Status = "cancelled"
)

var transitions = map[Status][]Status{
	StatusNew:        {StatusProcessing, StatusCancelled},
	StatusProcessing: {StatusCompleted, StatusCancelled},
}

func (s Status) Valid() bool {
	switch s {
	case StatusNew, StatusProcessing, StatusCompleted, StatusCancelled:
		return true
	}
	return false
}

func (s Status) CanTransitionTo(next Status) bool {
	return slices.Contains(transitions[s], next)
}

type Item struct {
	ProductID int64  `json:"product_id,omitempty" example:"42"`
	Name      string `json:"name" example:"Keyboard"`
	Quantity  int    `json:"quantity" example:"1"`
	Price     int64  `json:"price" example:"500000"`
}

type StockItem struct {
	ProductID int64
	Quantity  int
}

// CartItem is a row of the customer's cart. UpdatedAt tells the row apart
// from the same product put into the cart again later.
type CartItem struct {
	ProductID int64     `json:"product_id"`
	Quantity  int       `json:"quantity"`
	UpdatedAt time.Time `json:"updated_at"`
}

func (i CartItem) SameRow(other CartItem) bool {
	return i.ProductID == other.ProductID && i.UpdatedAt.Equal(other.UpdatedAt)
}

// CartRemoval names the cart rows that became an order and must leave the
// cart.
type CartRemoval struct {
	CustomerID int64      `json:"customer_id"`
	Items      []CartItem `json:"items"`
}

const (
	MaxItems          = 100
	MaxItemNameLength = 200
	MaxItemQuantity   = math.MaxInt32
)

func (i Item) Validate() error {
	if strings.TrimSpace(i.Name) == "" {
		return fmt.Errorf("%w: item name is required", ErrInvalidOrder)
	}
	if utf8.RuneCountInString(i.Name) > MaxItemNameLength {
		return fmt.Errorf("%w: item name must be at most %d characters long", ErrInvalidOrder, MaxItemNameLength)
	}
	if !utf8.ValidString(i.Name) || strings.ContainsFunc(i.Name, unicode.IsControl) {
		return fmt.Errorf("%w: item name must be valid UTF-8 text without control characters", ErrInvalidOrder)
	}
	if i.Quantity <= 0 || i.Quantity > MaxItemQuantity {
		return fmt.Errorf("%w: quantity of %q must be between 1 and %d", ErrInvalidOrder, i.Name, MaxItemQuantity)
	}
	if i.Price <= 0 {
		return fmt.Errorf("%w: price of %q must be greater than zero", ErrInvalidOrder, i.Name)
	}
	return nil
}

type StatusChange struct {
	Status    Status    `json:"status" example:"new"`
	ChangedAt time.Time `json:"changed_at" example:"2026-12-03T10:15:00Z"`
}

const (
	DeliveryFee      = 9900
	FreeDeliveryFrom = 150000
)

func DeliveryPrice(goods int64) int64 {
	if goods >= FreeDeliveryFrom {
		return 0
	}
	return DeliveryFee
}

const (
	MaxAddresses          = 10
	MaxAddressLabelLength = 40
	MaxAddressLineLength  = 200
	MaxAddressPartLength  = 10
	MaxCommentLength      = 300
)

type Address struct {
	ID       int64  `json:"id" example:"1"`
	Label    string `json:"label" example:"Дом"`
	Line     string `json:"line" example:"Садовая улица, 7, кв. 41"`
	Entrance string `json:"entrance" example:"2"`
	Floor    string `json:"floor" example:"5"`
}

func (a Address) Validate() error {
	if strings.TrimSpace(a.Line) == "" {
		return fmt.Errorf("%w: line is required", ErrInvalidAddress)
	}
	if err := validText("line", a.Line, MaxAddressLineLength); err != nil {
		return err
	}
	if err := validText("label", a.Label, MaxAddressLabelLength); err != nil {
		return err
	}
	if err := validText("entrance", a.Entrance, MaxAddressPartLength); err != nil {
		return err
	}
	return validText("floor", a.Floor, MaxAddressPartLength)
}

func validText(field, value string, limit int) error {
	if utf8.RuneCountInString(value) > limit {
		return fmt.Errorf("%w: %s must be at most %d characters long", ErrInvalidAddress, field, limit)
	}
	if !utf8.ValidString(value) || strings.ContainsFunc(value, unicode.IsControl) {
		return fmt.Errorf("%w: %s must be valid UTF-8 text without control characters", ErrInvalidAddress, field)
	}
	return nil
}

type Delivery struct {
	Address  string `json:"address" example:"Садовая улица, 7, кв. 41"`
	Entrance string `json:"entrance" example:"2"`
	Floor    string `json:"floor" example:"5"`
	Comment  string `json:"comment" example:"Домофон не работает"`
}

type Order struct {
	ID            int64          `json:"id" example:"1"`
	CustomerID    int64          `json:"customer_id" example:"1"`
	Items         []Item         `json:"items"`
	TotalPrice    int64          `json:"total_price" example:"500000"`
	DeliveryPrice int64          `json:"delivery_price" example:"0"`
	Delivery      Delivery       `json:"delivery,omitzero"`
	Status        Status         `json:"status" example:"new"`
	CreatedAt     time.Time      `json:"created_at" example:"2026-12-03T10:15:00Z"`
	History       []StatusChange `json:"-"`
	Version       int            `json:"-"`

	IdempotencyKey string     `json:"-"`
	ReservationID  string     `json:"-"`
	FromCart       []CartItem `json:"-"`
}

// CartRemoval names the cart rows the order was made from.
func (o *Order) CartRemoval() CartRemoval {
	return CartRemoval{CustomerID: o.CustomerID, Items: o.FromCart}
}

func New(customerID int64, items []Item, now time.Time) (Order, error) {
	if customerID <= 0 {
		return Order{}, fmt.Errorf("%w: customer id must be positive", ErrInvalidOrder)
	}
	if len(items) == 0 {
		return Order{}, fmt.Errorf("%w: order must contain at least one item", ErrInvalidOrder)
	}
	if len(items) > MaxItems {
		return Order{}, fmt.Errorf("%w: order must contain at most %d items", ErrInvalidOrder, MaxItems)
	}

	var total int64
	for _, item := range items {
		if err := item.Validate(); err != nil {
			return Order{}, err
		}
		if item.Price > (math.MaxInt64-total)/int64(item.Quantity) {
			return Order{}, fmt.Errorf("%w: total price is too large", ErrInvalidOrder)
		}
		total += item.Price * int64(item.Quantity)
	}

	return Order{
		CustomerID: customerID,
		Items:      slices.Clone(items),
		TotalPrice: total,
		Status:     StatusNew,
		CreatedAt:  now,
		History:    []StatusChange{{Status: StatusNew, ChangedAt: now}},
		Version:    1,
	}, nil
}

func (o *Order) ChangeStatus(next Status, at time.Time) error {
	if !next.Valid() {
		return fmt.Errorf("%w: %q", ErrInvalidStatus, next)
	}
	if !o.Status.CanTransitionTo(next) {
		return fmt.Errorf("%w: from %s to %s", ErrInvalidStatusTransition, o.Status, next)
	}

	o.Status = next
	o.History = append(o.History, StatusChange{Status: next, ChangedAt: at})
	return nil
}

const MaxIdempotencyKeyLength = 128

type NewItem struct {
	Name     string `json:"name" example:"Keyboard"`
	Quantity int    `json:"quantity" example:"1"`
	Price    int64  `json:"price" example:"500000"`
}

type CreateOrderInput struct {
	Items          []NewItem `json:"items"`
	IdempotencyKey string    `json:"-"`
}

type CheckoutInput struct {
	AddressID      int64  `json:"address_id" example:"1"`
	Comment        string `json:"comment" example:"Домофон не работает"`
	IdempotencyKey string `json:"-"`
}

type UpdateStatusInput struct {
	Status Status `json:"status" example:"processing"`
}

const (
	DefaultListLimit = 50
	MaxListLimit     = 200
)

type ListFilter struct {
	CustomerID  int64
	Status      Status
	NewestFirst bool
	Limit       int
	Offset      int
}

type Actor struct {
	UserID   int64
	Operator bool
}

func (a Actor) CanSee(o *Order) bool {
	return a.Operator || o.CustomerID == a.UserID
}
