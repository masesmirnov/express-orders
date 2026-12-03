package broker

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/twmb/franz-go/pkg/kgo"
)

// Follow reads the topic from its current end and hands every new record to
// handle until ctx is cancelled. It joins no consumer group: every process
// that follows the topic sees every record, which is what a live feed needs.
func Follow(ctx context.Context, brokers []string, topic string, handle func(payload []byte), logger *slog.Logger) error {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.ConsumeTopics(topic),
		kgo.ConsumeResetOffset(kgo.NewOffset().AtEnd()),
	)
	if err != nil {
		return fmt.Errorf("create Kafka client: %w", err)
	}
	defer client.Close()

	for {
		fetches := client.PollFetches(ctx)
		if ctx.Err() != nil {
			return nil
		}
		fetches.EachError(func(topic string, partition int32, err error) {
			logger.Warn("events were not fetched",
				slog.String("topic", topic),
				slog.Int("partition", int(partition)),
				slog.String("error", err.Error()),
			)
		})
		fetches.EachRecord(func(record *kgo.Record) {
			handle(record.Value)
		})
	}
}
