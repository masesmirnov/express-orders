package outbox

import "context"

const KindReleaseReservation = "release_reservation"

type Message struct {
	ID       int64
	Kind     string
	Key      string
	Payload  []byte
	Attempts int
}

// Store keeps messages for other systems in the database of the service, so
// a message is saved in the same transaction as the change it follows from.
//
// Claim hands out one due message and hides it from other workers until its
// next attempt. Every claim doubles the pause, so a message whose delivery
// failed or whose worker died comes back by itself. Delete removes a message
// that was delivered.
type Store interface {
	Claim(ctx context.Context) (Message, bool, error)
	Delete(ctx context.Context, id int64) error
}

// Handler delivers a message. It must be safe to call twice for the same
// message: delivery is at least once.
type Handler func(ctx context.Context, message Message) error
