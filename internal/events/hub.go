package events

import (
	"encoding/json"
	"sync"

	"github.com/masesmirnov/express-orders/internal/order"
)

const (
	subscriberBuffer = 64
	rememberedOrders = 100_000
)

// Hub hands order events to everyone who is watching them right now. It is a
// best-effort live feed: the delivery guarantee belongs to the outbox and
// Kafka, and the orders service keeps the state of an order whether a
// watcher has seen its events or not.
//
// The broker delivers an event at least once, so the hub drops a repeat or an
// older version of an order it has already passed on. It remembers versions
// of up to 100 000 orders and then forgets them all at once, so a repeat that
// comes later than that passes as new.
//
// Every watcher has a buffer of 64 events, more than a burst of changes
// normally brings. A watcher whose buffer is full misses events instead of
// holding the others back.
type Hub struct {
	mu          sync.Mutex
	subscribers map[chan []byte]struct{}
	versions    map[int64]int
	closed      bool
}

func NewHub() *Hub {
	return &Hub{
		subscribers: make(map[chan []byte]struct{}),
		versions:    make(map[int64]int),
	}
}

// Publish passes the event on and reports whether it was new.
func (h *Hub) Publish(payload []byte) bool {
	var event order.Event
	if err := json.Unmarshal(payload, &event); err != nil || event.OrderID == 0 {
		return false
	}

	h.mu.Lock()
	defer h.mu.Unlock()

	if event.Version <= h.versions[event.OrderID] {
		return false
	}
	if len(h.versions) >= rememberedOrders {
		clear(h.versions)
	}
	h.versions[event.OrderID] = event.Version

	for subscriber := range h.subscribers {
		select {
		case subscriber <- payload:
		default:
		}
	}
	return true
}

// Subscribe returns a stream of new events and a function that ends it. After
// Close the stream is ended from the start.
func (h *Hub) Subscribe() (<-chan []byte, func()) {
	subscriber := make(chan []byte, subscriberBuffer)

	h.mu.Lock()
	if h.closed {
		close(subscriber)
	} else {
		h.subscribers[subscriber] = struct{}{}
	}
	h.mu.Unlock()

	return subscriber, func() {
		h.mu.Lock()
		delete(h.subscribers, subscriber)
		h.mu.Unlock()
	}
}

// Close ends every stream, so the watchers disconnect and the server that
// serves them can stop.
func (h *Hub) Close() {
	h.mu.Lock()
	defer h.mu.Unlock()

	h.closed = true
	for subscriber := range h.subscribers {
		close(subscriber)
		delete(h.subscribers, subscriber)
	}
}
