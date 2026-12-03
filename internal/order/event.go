package order

import "time"

const (
	EventCreated       = "order.created"
	EventStatusChanged = "order.status_changed"
)

// Event tells other systems what happened to an order. The order id and the
// version identify it: a consumer that has already seen this pair skips the
// repeat, and a lower version than the one it has seen is out of date.
type Event struct {
	Type       string    `json:"type"`
	OrderID    int64     `json:"order_id"`
	CustomerID int64     `json:"customer_id"`
	Status     Status    `json:"status"`
	TotalPrice int64     `json:"total_price"`
	Version    int       `json:"version"`
	OccurredAt time.Time `json:"occurred_at"`
}

// LastEvent describes the latest change of a stored order.
func (o *Order) LastEvent() Event {
	event := Event{
		Type:       EventStatusChanged,
		OrderID:    o.ID,
		CustomerID: o.CustomerID,
		Status:     o.Status,
		TotalPrice: o.TotalPrice,
		Version:    o.Version,
	}
	if len(o.History) == 1 {
		event.Type = EventCreated
	}
	if len(o.History) > 0 {
		event.OccurredAt = o.History[len(o.History)-1].ChangedAt
	}
	return event
}
