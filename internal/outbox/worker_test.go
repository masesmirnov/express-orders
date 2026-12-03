package outbox_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/testutil"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/masesmirnov/express-orders/internal/outbox"
)

type fakeStore struct {
	mu           sync.Mutex
	due          []outbox.Message
	claimErr     error
	failedClaims int
	deleted      []int64
	redeliver    bool
	pending      []outbox.Message
}

func (s *fakeStore) Claim(_ context.Context, limit int) ([]outbox.Message, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.claimErr != nil {
		s.failedClaims++
		return nil, s.claimErr
	}
	if len(s.due) == 0 && s.redeliver {
		s.due, s.pending = s.pending, nil
		return nil, nil
	}
	claimed := s.due[:min(limit, len(s.due))]
	s.due = s.due[len(claimed):]
	s.pending = append(s.pending, claimed...)
	return claimed, nil
}

func (s *fakeStore) Delete(_ context.Context, ids ...int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.deleted = append(s.deleted, ids...)
	slices.Sort(s.deleted)
	s.pending = slices.DeleteFunc(s.pending, func(message outbox.Message) bool {
		return slices.Contains(ids, message.ID)
	})
	return nil
}

func (s *fakeStore) add(message outbox.Message) {
	s.mu.Lock()
	defer s.mu.Unlock()

	s.due = append(s.due, message)
}

func (s *fakeStore) deletedIDs() []int64 {
	s.mu.Lock()
	defer s.mu.Unlock()

	return append([]int64(nil), s.deleted...)
}

func (s *fakeStore) failedClaimCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	return s.failedClaims
}

func receive[T any](t *testing.T, ch <-chan T) T {
	t.Helper()

	select {
	case value := <-ch:
		return value
	case <-time.After(time.Second):
		t.Fatal("nothing arrived in time")
		var zero T
		return zero
	}
}

func run(t *testing.T, store *fakeStore, handlers map[string]outbox.Handler) *prometheus.Registry {
	t.Helper()

	registry := prometheus.NewRegistry()
	worker := outbox.NewWorker(store, handlers, 5*time.Millisecond, slog.New(slog.NewJSONHandler(io.Discard, nil)), registry)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()
	t.Cleanup(func() {
		cancel()
		<-done
	})
	return registry
}

func TestWorker_DeliversAndDeletes(t *testing.T) {
	t.Parallel()

	store := &fakeStore{due: []outbox.Message{
		{ID: 1, Kind: "release", Key: "a"},
		{ID: 2, Kind: "release", Key: "b"},
	}}
	keys := make(chan string, 3)
	run(t, store, map[string]outbox.Handler{
		"release": func(_ context.Context, message outbox.Message) error {
			keys <- message.Key
			return nil
		},
	})

	assert.ElementsMatch(t, []string{"a", "b"}, []string{receive(t, keys), receive(t, keys)})
	require.Eventually(t, func() bool { return len(store.deletedIDs()) == 2 }, time.Second, 5*time.Millisecond)

	store.add(outbox.Message{ID: 3, Kind: "release", Key: "c"})

	assert.Equal(t, "c", receive(t, keys))
	require.Eventually(t, func() bool { return len(store.deletedIDs()) == 3 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []int64{1, 2, 3}, store.deletedIDs())
}

func TestWorker_DeliversABatchInParallel(t *testing.T) {
	t.Parallel()

	const messages = 10
	store := &fakeStore{}
	for id := int64(1); id <= messages; id++ {
		store.due = append(store.due, outbox.Message{ID: id, Kind: "release", Key: fmt.Sprintf("product-%d", id)})
	}
	var inFlight sync.WaitGroup
	inFlight.Add(messages)
	together := make(chan struct{})
	go func() {
		inFlight.Wait()
		close(together)
	}()
	run(t, store, map[string]outbox.Handler{
		"release": func(ctx context.Context, _ outbox.Message) error {
			inFlight.Done()
			select {
			case <-together:
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		},
	})

	require.Eventually(t, func() bool { return len(store.deletedIDs()) == messages }, 2*time.Second, 5*time.Millisecond,
		"every handler waits until all of them are running, so a sequential worker never gets here")
}

func TestWorker_KeepsMessageThatWasNotDelivered(t *testing.T) {
	t.Parallel()

	store := &fakeStore{due: []outbox.Message{
		{ID: 1, Kind: "release", Key: "catalog is down"},
		{ID: 2, Kind: "unknown", Key: "nobody handles it"},
		{ID: 3, Kind: "release", Key: "fine"},
	}}
	registry := run(t, store, map[string]outbox.Handler{
		"release": func(_ context.Context, message outbox.Message) error {
			if message.ID == 1 {
				return errors.New("catalog is unavailable")
			}
			return nil
		},
	})

	require.Eventually(t, func() bool { return len(store.deletedIDs()) == 1 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []int64{3}, store.deletedIDs())
	require.NoError(t, testutil.GatherAndCompare(registry, strings.NewReader(`
		# HELP outbox_deliveries_total Delivery attempts of outbox messages by kind and result.
		# TYPE outbox_deliveries_total counter
		outbox_deliveries_total{kind="release",result="delivered"} 1
		outbox_deliveries_total{kind="release",result="failed"} 1
	`), "outbox_deliveries_total"))
}

func TestWorker_RetriesMessageUntilItIsDelivered(t *testing.T) {
	t.Parallel()

	const failures = 3
	store := &fakeStore{redeliver: true, due: []outbox.Message{
		{ID: 1, Kind: "release", Key: "catalog is down"},
		{ID: 2, Kind: "release", Key: "fine"},
	}}
	var attempts atomic.Int32
	deletedBeforeSuccess := make(chan []int64, 1)
	run(t, store, map[string]outbox.Handler{
		"release": func(_ context.Context, message outbox.Message) error {
			if message.ID != 1 {
				return nil
			}
			if attempts.Add(1) <= failures {
				return errors.New("catalog is unavailable")
			}
			deletedBeforeSuccess <- store.deletedIDs()
			return nil
		},
	})

	assert.Equal(t, []int64{2}, receive(t, deletedBeforeSuccess))
	require.Eventually(t, func() bool { return len(store.deletedIDs()) == 2 }, time.Second, 5*time.Millisecond)
	assert.Equal(t, []int64{1, 2}, store.deletedIDs())
	assert.Equal(t, int32(failures+1), attempts.Load())
}

func TestWorker_FinishesDeliveryOnShutdown(t *testing.T) {
	t.Parallel()

	store := &fakeStore{due: []outbox.Message{{ID: 1, Kind: "release", Key: "a"}}}
	started, release := make(chan struct{}), make(chan struct{})
	handlers := map[string]outbox.Handler{
		"release": func(ctx context.Context, _ outbox.Message) error {
			close(started)
			<-release
			return ctx.Err()
		},
	}
	worker := outbox.NewWorker(store, handlers, 5*time.Millisecond, slog.New(slog.NewJSONHandler(io.Discard, nil)), prometheus.NewRegistry())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		worker.Run(ctx)
	}()

	receive(t, started)
	cancel()
	close(release)
	receive(t, done)

	assert.Equal(t, []int64{1}, store.deletedIDs())
}

func TestWorker_SurvivesStoreFailure(t *testing.T) {
	t.Parallel()

	store := &fakeStore{claimErr: errors.New("database is unavailable")}
	delivered := make(chan struct{})
	run(t, store, map[string]outbox.Handler{
		"release": func(context.Context, outbox.Message) error {
			close(delivered)
			return nil
		},
	})

	require.Eventually(t, func() bool { return store.failedClaimCount() >= 2 }, time.Second, 5*time.Millisecond,
		"the worker keeps claiming after a failed claim")
	store.mu.Lock()
	store.claimErr = nil
	store.due = []outbox.Message{{ID: 1, Kind: "release", Key: "a"}}
	store.mu.Unlock()

	select {
	case <-delivered:
	case <-time.After(time.Second):
		t.Fatal("worker did not recover after the store failure")
	}
}
