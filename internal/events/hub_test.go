package events_test

import (
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/events"
)

func event(orderID, version int) []byte {
	return fmt.Appendf(nil, `{"type":"order.status_changed","order_id":%d,"version":%d}`, orderID, version)
}

func TestHub_DropsRepeatsAndOlderVersions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		payload []byte
		want    bool
	}{
		{name: "first event of an order", payload: event(7, 1), want: true},
		{name: "the same event again", payload: event(7, 1), want: false},
		{name: "next version", payload: event(7, 3), want: true},
		{name: "older version that arrived late", payload: event(7, 2), want: false},
		{name: "another order", payload: event(8, 1), want: true},
		{name: "not an event", payload: []byte(`{"hello":"world"}`), want: false},
		{name: "broken JSON", payload: []byte(`{`), want: false},
	}

	hub := events.NewHub()
	stream, cancel := hub.Subscribe()
	defer cancel()

	delivered := 0
	for _, tt := range tests {
		assert.Equal(t, tt.want, hub.Publish(tt.payload), tt.name)
		if tt.want {
			delivered++
		}
	}

	require.Len(t, stream, delivered)
	assert.JSONEq(t, string(event(7, 1)), string(<-stream))
	assert.JSONEq(t, string(event(7, 3)), string(<-stream))
	assert.JSONEq(t, string(event(8, 1)), string(<-stream))
}

func TestHub_SlowWatcherDoesNotBlockTheOthers(t *testing.T) {
	t.Parallel()

	hub := events.NewHub()
	slow, cancelSlow := hub.Subscribe()
	defer cancelSlow()
	fast, cancelFast := hub.Subscribe()
	defer cancelFast()

	const sent = 200
	received := 0
	for version := 1; version <= sent; version++ {
		require.True(t, hub.Publish(event(1, version)))
		<-fast
		received++
	}

	assert.Equal(t, sent, received)
	assert.Less(t, len(slow), sent)
}

func TestHub_CloseEndsEveryStream(t *testing.T) {
	t.Parallel()

	hub := events.NewHub()
	stream, cancel := hub.Subscribe()

	hub.Close()
	cancel()

	_, open := <-stream
	assert.False(t, open)
	late, cancelLate := hub.Subscribe()
	defer cancelLate()
	_, open = <-late
	assert.False(t, open)
	assert.True(t, hub.Publish(event(1, 1)))
}

func TestHub_CancelledWatcherGetsNothing(t *testing.T) {
	t.Parallel()

	hub := events.NewHub()
	stream, cancel := hub.Subscribe()
	cancel()

	require.True(t, hub.Publish(event(1, 1)))

	assert.Empty(t, stream)
}
