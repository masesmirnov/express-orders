//go:build integration

package broker_test

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/twmb/franz-go/pkg/kadm"
	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/masesmirnov/express-orders/internal/broker"
	"github.com/masesmirnov/express-orders/internal/outbox"
)

func TestPublisher_KeepsOrderWithinKey(t *testing.T) {
	brokers := strings.Split(os.Getenv("TEST_KAFKA_BROKERS"), ",")
	require.NotEmpty(t, brokers[0], "TEST_KAFKA_BROKERS is required for integration tests")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	topic := "orders.events.test-" + uuid.NewString()
	consumer, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtStart()),
	)
	require.NoError(t, err)
	defer consumer.Close()
	admin := kadm.NewClient(consumer)
	_, err = admin.CreateTopic(ctx, 3, 1, nil, topic)
	require.NoError(t, err)
	defer func() { _, _ = admin.DeleteTopic(context.Background(), topic) }()

	publisher, err := broker.NewPublisher(brokers, topic)
	require.NoError(t, err)
	defer publisher.Close()

	sent := []outbox.Message{
		{Key: "41", Payload: []byte(`{"order_id":41,"version":1}`)},
		{Key: "42", Payload: []byte(`{"order_id":42,"version":1}`)},
		{Key: "41", Payload: []byte(`{"order_id":41,"version":2}`)},
		{Key: "41", Payload: []byte(`{"order_id":41,"version":3}`)},
		{Key: "42", Payload: []byte(`{"order_id":42,"version":2}`)},
	}
	for _, message := range sent {
		require.NoError(t, publisher.Publish(ctx, message))
	}

	received := map[string][]string{}
	partitions := map[string]map[int32]bool{}
	for count := 0; count < len(sent); {
		fetches := consumer.PollFetches(ctx)
		require.NoError(t, fetches.Err())
		fetches.EachRecord(func(record *kgo.Record) {
			key := string(record.Key)
			received[key] = append(received[key], string(record.Value))
			if partitions[key] == nil {
				partitions[key] = map[int32]bool{}
			}
			partitions[key][record.Partition] = true
			count++
		})
	}

	assert.Equal(t, []string{
		`{"order_id":41,"version":1}`,
		`{"order_id":41,"version":2}`,
		`{"order_id":41,"version":3}`,
	}, received["41"])
	assert.Equal(t, []string{
		`{"order_id":42,"version":1}`,
		`{"order_id":42,"version":2}`,
	}, received["42"])
	assert.Len(t, partitions["41"], 1)
	assert.Len(t, partitions["42"], 1)
}

func TestPublisher_FailsWhenTheBrokerIsDown(t *testing.T) {
	publisher, err := broker.NewPublisher([]string{"127.0.0.1:1"}, "orders.events")
	require.NoError(t, err)
	defer publisher.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()

	err = publisher.Publish(ctx, outbox.Message{Key: "41", Payload: []byte(`{}`)})

	require.Error(t, err)
}
