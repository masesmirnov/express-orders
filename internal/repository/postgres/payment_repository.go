package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/payment"
)

const paymentColumns = `order_id, id, status, amount, confirmation_url, updated_at`

type PaymentRepository struct {
	pool *pgxpool.Pool
}

func NewPaymentRepository(pool *pgxpool.Pool) *PaymentRepository {
	return &PaymentRepository{pool: pool}
}

func (r *PaymentRepository) Get(ctx context.Context, orderID int64) (payment.Payment, error) {
	return r.one(ctx, `SELECT `+paymentColumns+` FROM payments WHERE order_id = $1`, orderID)
}

func (r *PaymentRepository) Save(ctx context.Context, value payment.Payment) (payment.Payment, error) {
	return r.one(ctx, `
		INSERT INTO payments (order_id, id, status, amount, confirmation_url)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (order_id) DO UPDATE
		SET id = EXCLUDED.id, status = EXCLUDED.status, amount = EXCLUDED.amount,
		    confirmation_url = EXCLUDED.confirmation_url, updated_at = now()
		WHERE payments.status = 'canceled'
		RETURNING `+paymentColumns,
		value.OrderID, value.ID, value.Status, value.Amount, value.ConfirmationURL)
}

func (r *PaymentRepository) SetStatus(ctx context.Context, id string, status payment.Status) (payment.Payment, error) {
	updated, err := r.one(ctx, `
		UPDATE payments SET status = $2, updated_at = now()
		WHERE id = $1 AND status NOT IN ('succeeded', 'canceled')
		RETURNING `+paymentColumns, id, status)
	if errors.Is(err, payment.ErrNotFound) {
		return r.one(ctx, `SELECT `+paymentColumns+` FROM payments WHERE id = $1`, id)
	}
	return updated, err
}

func (r *PaymentRepository) one(ctx context.Context, query string, args ...any) (payment.Payment, error) {
	var found payment.Payment
	err := r.pool.QueryRow(ctx, query, args...).Scan(&found.OrderID, &found.ID, &found.Status, &found.Amount, &found.ConfirmationURL, &found.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return payment.Payment{}, payment.ErrNotFound
	}
	if err != nil {
		return payment.Payment{}, fmt.Errorf("query payment: %w", err)
	}
	found.UpdatedAt = found.UpdatedAt.UTC()
	return found, nil
}
