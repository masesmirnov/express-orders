package postgres

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/cart"
)

type CartRepository struct {
	pool *pgxpool.Pool
}

func NewCartRepository(pool *pgxpool.Pool) *CartRepository {
	return &CartRepository{pool: pool}
}

func (r *CartRepository) Get(ctx context.Context, userID int64) ([]cart.Item, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT product_id, quantity, updated_at
		 FROM cart_items
		 WHERE user_id = $1
		 ORDER BY product_id`,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("select cart items: %w", err)
	}

	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (cart.Item, error) {
		var item cart.Item
		err := row.Scan(&item.ProductID, &item.Quantity, &item.UpdatedAt)
		return item, err
	})
	if err != nil {
		return nil, fmt.Errorf("select cart items: %w", err)
	}
	return items, nil
}

func (r *CartRepository) Set(ctx context.Context, userID int64, item cart.Item) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO cart_items (user_id, product_id, quantity)
		 VALUES ($1, $2, $3)
		 ON CONFLICT (user_id, product_id)
		 DO UPDATE SET quantity = EXCLUDED.quantity, updated_at = now()`,
		userID, item.ProductID, item.Quantity,
	)
	if err != nil {
		return fmt.Errorf("upsert cart item: %w", err)
	}
	return nil
}

func (r *CartRepository) Remove(ctx context.Context, userID, productID int64) error {
	_, err := r.pool.Exec(ctx,
		`DELETE FROM cart_items WHERE user_id = $1 AND product_id = $2`,
		userID, productID,
	)
	if err != nil {
		return fmt.Errorf("delete cart item: %w", err)
	}
	return nil
}

func (r *CartRepository) RemoveItems(ctx context.Context, userID int64, items []cart.Item) error {
	productIDs := make([]int64, 0, len(items))
	changes := make([]time.Time, 0, len(items))
	for _, item := range items {
		productIDs = append(productIDs, item.ProductID)
		changes = append(changes, item.UpdatedAt)
	}

	_, err := r.pool.Exec(ctx,
		`DELETE FROM cart_items
		 WHERE user_id = $1
		   AND (product_id, updated_at) IN (SELECT * FROM unnest($2::bigint[], $3::timestamptz[]))`,
		userID, productIDs, changes,
	)
	if err != nil {
		return fmt.Errorf("delete cart items: %w", err)
	}
	return nil
}

func (r *CartRepository) Clear(ctx context.Context, userID int64) error {
	_, err := r.pool.Exec(ctx, `DELETE FROM cart_items WHERE user_id = $1`, userID)
	if err != nil {
		return fmt.Errorf("delete cart: %w", err)
	}
	return nil
}
