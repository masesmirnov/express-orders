package postgres

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/outbox"
)

type OutboxRepository struct {
	pool *pgxpool.Pool
}

func NewOutboxRepository(pool *pgxpool.Pool) *OutboxRepository {
	return &OutboxRepository{pool: pool}
}

func (r *OutboxRepository) Claim(ctx context.Context, limit int) ([]outbox.Message, error) {
	rows, err := r.pool.Query(ctx,
		`UPDATE outbox
		 SET attempts = attempts + 1,
		     available_at = now() + interval '5 seconds' * 2 ^ LEAST(attempts, 6)
		 WHERE id IN (
		     SELECT id
		     FROM outbox AS next
		     WHERE available_at <= now()
		       AND NOT EXISTS (
		           SELECT 1
		           FROM outbox AS earlier
		           WHERE earlier.kind = next.kind AND earlier.key = next.key AND earlier.id < next.id
		       )
		     ORDER BY id
		     LIMIT $1
		     FOR UPDATE SKIP LOCKED
		 )
		 RETURNING id, kind, key, payload, attempts, traceparent`,
		limit,
	)
	if err != nil {
		return nil, fmt.Errorf("claim outbox messages: %w", err)
	}
	messages, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (outbox.Message, error) {
		var message outbox.Message
		err := row.Scan(&message.ID, &message.Kind, &message.Key, &message.Payload, &message.Attempts, &message.TraceParent)
		return message, err
	})
	if err != nil {
		return nil, fmt.Errorf("claim outbox messages: %w", err)
	}
	return messages, nil
}

func (r *OutboxRepository) Delete(ctx context.Context, ids ...int64) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM outbox WHERE id = ANY($1)`, ids); err != nil {
		return fmt.Errorf("delete outbox messages: %w", err)
	}
	return nil
}
