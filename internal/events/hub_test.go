package events_test

import (
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/events"
)

const waitTimeout = time.Second

func event(orderID, version int) []byte {
	return fmt.Appendf(nil, `{"type":"order.status_changed","order_id":%d,"version":%d}`, orderID, version)
}

func receive(t *testing.T, stream <-chan []byte) []byte {
	t.Helper()

	select {
	case payload := <-stream:
		return payload
	case <-time.After(waitTimeout):
		t.Fatal("no event arrived")
		return nil
	}
}

func requireClosed(t *testing.T, stream <-chan []byte) {
	t.Helper()

	for {
		select {
		case _, open := <-stream:
			if !open {
				return
			}
		case <-time.After(waitTimeout):
			t.Fatal("stream was not closed")
		}
	}
}

func TestHub_DropsRepeatsAndOlderVersions(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		before  [][]byte
		payload []byte
		want    bool
	}{
		{name: "first event of an order", payload: event(7, 1), want: true},
		{name: "the same event again", before: [][]byte{event(7, 1)}, payload: event(7, 1), want: false},
		{name: "next version", before: [][]byte{event(7, 1)}, payload: event(7, 3), want: true},
		{name: "older version that arrived late", before: [][]byte{event(7, 1), event(7, 3)}, payload: event(7, 2), want: false},
		{name: "another order", before: [][]byte{event(7, 3)}, payload: event(8, 1), want: true},
		{name: "not an event", payload: []byte(`{"hello":"world"}`), want: false},
		{name: "broken JSON", payload: []byte(`{`), want: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			hub := events.NewHub()
			for _, payload := range tt.before {
				require.True(t, hub.Publish(payload))
			}
			stream, cancel := hub.Subscribe()
			defer cancel()

			published := hub.Publish(tt.payload)

			assert.Equal(t, tt.want, published)
			if !tt.want {
				assert.Empty(t, stream)
				return
			}
			require.Len(t, stream, 1)
			assert.JSONEq(t, string(tt.payload), string(<-stream))
		})
	}
}

func TestHub_SlowWatcherDoesNotBlockTheOthers(t *testing.T) {
	t.Parallel()

	hub := events.NewHub()
	slow, cancelSlow := hub.Subscribe()
	defer cancelSlow()
	fast, cancelFast := hub.Subscribe()
	defer cancelFast()

	const sent = 200
	for version := 1; version <= sent; version++ {
		require.True(t, hub.Publish(event(1, version)))

		assert.JSONEq(t, string(event(1, version)), string(receive(t, fast)))
	}

	require.Less(t, cap(slow), sent)
	assert.Equal(t, cap(slow), len(slow))
	assert.JSONEq(t, string(event(1, 1)), string(<-slow))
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

func TestHub_ConcurrentPublishSubscribeAndClose(t *testing.T) {
	t.Parallel()

	const (
		publishers = 8
		watchers   = 8
		versions   = 100
	)
	hub := events.NewHub()
	start := make(chan struct{})
	kept := make(chan (<-chan []byte), watchers)
	var wg sync.WaitGroup
	for publisher := range publishers {
		wg.Go(func() {
			<-start
			for version := 1; version <= versions; version++ {
				hub.Publish(event(publisher+1, version))
			}
		})
	}
	for watcher := range watchers {
		wg.Go(func() {
			<-start
			stream, cancel := hub.Subscribe()
			if watcher%2 == 0 {
				select {
				case <-stream:
				default:
				}
				cancel()
				return
			}
			kept <- stream
		})
	}
	wg.Go(func() {
		<-start
		hub.Close()
	})

	close(start)
	wg.Wait()
	close(kept)

	for stream := range kept {
		requireClosed(t, stream)
	}
	assert.True(t, hub.Publish(event(publishers+1, 1)))
}
