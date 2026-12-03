package postgres

import (
	"context"
	"errors"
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

func (r *OutboxRepository) Claim(ctx context.Context) (outbox.Message, bool, error) {
	var message outbox.Message
	err := r.pool.QueryRow(ctx,
		`UPDATE outbox
		 SET attempts = attempts + 1,
		     available_at = now() + interval '5 seconds' * 2 ^ LEAST(attempts, 6)
		 WHERE id = (
		     SELECT id
		     FROM outbox AS next
		     WHERE available_at <= now()
		       AND NOT EXISTS (
		           SELECT 1
		           FROM outbox AS earlier
		           WHERE earlier.kind = next.kind AND earlier.key = next.key AND earlier.id < next.id
		       )
		     ORDER BY id
		     LIMIT 1
		     FOR UPDATE SKIP LOCKED
		 )
		 RETURNING id, kind, key, payload, attempts, traceparent`,
	).Scan(&message.ID, &message.Kind, &message.Key, &message.Payload, &message.Attempts, &message.TraceParent)
	if errors.Is(err, pgx.ErrNoRows) {
		return outbox.Message{}, false, nil
	}
	if err != nil {
		return outbox.Message{}, false, fmt.Errorf("claim outbox message: %w", err)
	}
	return message, true, nil
}

func (r *OutboxRepository) Delete(ctx context.Context, id int64) error {
	if _, err := r.pool.Exec(ctx, `DELETE FROM outbox WHERE id = $1`, id); err != nil {
		return fmt.Errorf("delete outbox message: %w", err)
	}
	return nil
}
