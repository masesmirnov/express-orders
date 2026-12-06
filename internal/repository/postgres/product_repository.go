package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/catalog"
)

type ProductRepository struct {
	pool *pgxpool.Pool
}

func NewProductRepository(pool *pgxpool.Pool) *ProductRepository {
	return &ProductRepository{pool: pool}
}

func (r *ProductRepository) List(ctx context.Context, limit, offset int) ([]catalog.Product, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, name, price, stock, category, image, weight
		 FROM products
		 ORDER BY id
		 LIMIT $1 OFFSET $2`,
		limit, offset,
	)
	if err != nil {
		return nil, fmt.Errorf("select products: %w", err)
	}
	return collectProducts(rows)
}

func (r *ProductRepository) GetByIDs(ctx context.Context, ids []int64) ([]catalog.Product, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, name, price, stock, category, image, weight
		 FROM products
		 WHERE id = ANY($1)
		 ORDER BY id`,
		ids,
	)
	if err != nil {
		return nil, fmt.Errorf("select products: %w", err)
	}
	return collectProducts(rows)
}

func (r *ProductRepository) Reserve(ctx context.Context, reservationID string, items []catalog.StockItem) ([]catalog.ReservedItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`INSERT INTO reservations (id, status)
		 VALUES ($1, 'active')
		 ON CONFLICT (id) DO NOTHING`,
		reservationID,
	)
	if err != nil {
		return nil, fmt.Errorf("insert reservation: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return r.storedReservation(ctx, tx, reservationID)
	}

	batch := &pgx.Batch{}
	for _, item := range items {
		batch.Queue(
			`UPDATE products
			 SET stock = stock - $2
			 WHERE id = $1 AND stock >= $2
			 RETURNING name, price`,
			item.ProductID, item.Quantity,
		)
		batch.Queue(
			`INSERT INTO reservation_items (reservation_id, product_id, name, price, quantity)
			 SELECT $1, id, name, price, $3
			 FROM products
			 WHERE id = $2`,
			reservationID, item.ProductID, item.Quantity,
		)
	}
	results := tx.SendBatch(ctx, batch)

	reserved := make([]catalog.ReservedItem, 0, len(items))
	for _, item := range items {
		taken := catalog.ReservedItem{ProductID: item.ProductID, Quantity: item.Quantity}
		err := results.QueryRow().Scan(&taken.Name, &taken.Price)
		if errors.Is(err, pgx.ErrNoRows) {
			_ = results.Close()
			return nil, r.reserveFailure(ctx, tx, item.ProductID)
		}
		if err != nil {
			_ = results.Close()
			return nil, fmt.Errorf("take product %d out of stock: %w", item.ProductID, err)
		}
		if _, err := results.Exec(); err != nil {
			_ = results.Close()
			return nil, fmt.Errorf("insert reservation item: %w", err)
		}
		reserved = append(reserved, taken)
	}
	if err := results.Close(); err != nil {
		return nil, fmt.Errorf("reserve products: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return reserved, nil
}

func (r *ProductRepository) Release(ctx context.Context, reservationID string) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	_, err = tx.Exec(ctx,
		`INSERT INTO reservations (id, status, released_at)
		 VALUES ($1, 'released', now())
		 ON CONFLICT (id) DO NOTHING`,
		reservationID,
	)
	if err != nil {
		return fmt.Errorf("record released reservation: %w", err)
	}

	tag, err := tx.Exec(ctx,
		`UPDATE reservations
		 SET status = 'released', released_at = now()
		 WHERE id = $1 AND status = 'active'`,
		reservationID,
	)
	if err != nil {
		return fmt.Errorf("mark reservation released: %w", err)
	}

	if tag.RowsAffected() == 1 {
		items, err := r.reservationItems(ctx, tx, reservationID)
		if err != nil {
			return err
		}

		batch := &pgx.Batch{}
		for _, item := range items {
			batch.Queue(`UPDATE products SET stock = stock + $2 WHERE id = $1`, item.ProductID, item.Quantity)
		}
		if err := tx.SendBatch(ctx, batch).Close(); err != nil {
			return fmt.Errorf("return reservation to stock: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

func (r *ProductRepository) storedReservation(ctx context.Context, tx pgx.Tx, reservationID string) ([]catalog.ReservedItem, error) {
	var status string
	err := tx.QueryRow(ctx, `SELECT status FROM reservations WHERE id = $1`, reservationID).Scan(&status)
	if err != nil {
		return nil, fmt.Errorf("select reservation: %w", err)
	}
	if status == "released" {
		return nil, catalog.ErrReservationReleased
	}
	return r.reservationItems(ctx, tx, reservationID)
}

func (r *ProductRepository) reservationItems(ctx context.Context, tx pgx.Tx, reservationID string) ([]catalog.ReservedItem, error) {
	rows, err := tx.Query(ctx,
		`SELECT product_id, name, price, quantity
		 FROM reservation_items
		 WHERE reservation_id = $1
		 ORDER BY product_id`,
		reservationID,
	)
	if err != nil {
		return nil, fmt.Errorf("select reservation items: %w", err)
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (catalog.ReservedItem, error) {
		var item catalog.ReservedItem
		err := row.Scan(&item.ProductID, &item.Name, &item.Price, &item.Quantity)
		return item, err
	})
	if err != nil {
		return nil, fmt.Errorf("select reservation items: %w", err)
	}
	return items, nil
}

func (r *ProductRepository) reserveFailure(ctx context.Context, tx pgx.Tx, productID int64) error {
	var exists bool
	err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM products WHERE id = $1)`, productID).Scan(&exists)
	if err != nil {
		return fmt.Errorf("check product %d: %w", productID, err)
	}
	if !exists {
		return fmt.Errorf("product %d: %w", productID, catalog.ErrProductNotFound)
	}
	return fmt.Errorf("product %d: %w", productID, catalog.ErrOutOfStock)
}

func collectProducts(rows pgx.Rows) ([]catalog.Product, error) {
	products, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (catalog.Product, error) {
		var product catalog.Product
		err := row.Scan(&product.ID, &product.Name, &product.Price, &product.Stock, &product.Category, &product.Image, &product.Weight)
		return product, err
	})
	if err != nil {
		return nil, fmt.Errorf("select products: %w", err)
	}
	return products, nil
}
