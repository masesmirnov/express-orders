package broker

import (
	"context"
	"fmt"

	"github.com/twmb/franz-go/pkg/kgo"

	"github.com/masesmirnov/express-orders/internal/outbox"
)

type Publisher struct {
	client *kgo.Client
}

// NewPublisher prepares a Kafka producer. It connects on the first publish,
// so the service starts even when the broker is down.
func NewPublisher(brokers []string, topic string) (*Publisher, error) {
	client, err := kgo.NewClient(
		kgo.SeedBrokers(brokers...),
		kgo.DefaultProduceTopic(topic),
		kgo.RequiredAcks(kgo.AllISRAcks()),
	)
	if err != nil {
		return nil, fmt.Errorf("create Kafka client: %w", err)
	}
	return &Publisher{client: client}, nil
}

// Publish sends the message and waits until the broker has stored it. The
// message key becomes the record key, so messages with one key go to one
// partition and keep their order.
func (p *Publisher) Publish(ctx context.Context, message outbox.Message) error {
	record := &kgo.Record{Key: []byte(message.Key), Value: message.Payload}
	if err := p.client.ProduceSync(ctx, record).FirstErr(); err != nil {
		return fmt.Errorf("publish to Kafka: %w", err)
	}
	return nil
}

func (p *Publisher) Close() {
	p.client.Close()
}
