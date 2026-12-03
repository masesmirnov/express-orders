package outbox

import "context"

const (
	KindReleaseReservation = "release_reservation"
	KindOrderEvent         = "order_event"
)

type Message struct {
	ID       int64
	Kind     string
	Key      string
	Payload  []byte
	Attempts int

	// TraceParent names the request that saved the message, so its delivery
	// shows up in the trace of that request.
	TraceParent string
}

// Store keeps messages for other systems in the database of the service, so
// a message is saved in the same transaction as the change it follows from.
//
// Claim hands out up to limit due messages and hides them from other workers
// until their next attempt. Every claim doubles the pause, so a message whose
// delivery failed or whose worker died comes back by itself. Messages of one
// kind with the same key are handed out strictly in the order they were
// saved: the next one waits until the previous one is deleted, so one batch
// never holds two of them and its messages can be delivered in parallel.
// Delete removes messages that were delivered.
type Store interface {
	Claim(ctx context.Context, limit int) ([]Message, error)
	Delete(ctx context.Context, ids ...int64) error
}

// Handler delivers a message. It must be safe to call twice for the same
// message: delivery is at least once.
type Handler func(ctx context.Context, message Message) error
