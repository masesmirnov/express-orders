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
		`SELECT id, name, price, stock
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
		`SELECT id, name, price, stock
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

func (r *ProductRepository) Reserve(ctx context.Context, items []catalog.StockItem) ([]catalog.ReservedItem, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return nil, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	reserved := make([]catalog.ReservedItem, 0, len(items))
	for _, item := range items {
		taken := catalog.ReservedItem{ProductID: item.ProductID, Quantity: item.Quantity}
		err := tx.QueryRow(ctx,
			`UPDATE products
			 SET stock = stock - $2
			 WHERE id = $1 AND stock >= $2
			 RETURNING name, price`,
			item.ProductID, item.Quantity,
		).Scan(&taken.Name, &taken.Price)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil, r.reserveFailure(ctx, tx, item.ProductID)
		}
		if err != nil {
			return nil, fmt.Errorf("take product %d out of stock: %w", item.ProductID, err)
		}
		reserved = append(reserved, taken)
	}

	if err := tx.Commit(ctx); err != nil {
		return nil, fmt.Errorf("commit transaction: %w", err)
	}
	return reserved, nil
}

func (r *ProductRepository) Release(ctx context.Context, items []catalog.StockItem) error {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	for _, item := range items {
		tag, err := tx.Exec(ctx,
			`UPDATE products
			 SET stock = stock + $2
			 WHERE id = $1`,
			item.ProductID, item.Quantity,
		)
		if err != nil {
			return fmt.Errorf("return product %d to stock: %w", item.ProductID, err)
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("product %d: %w", item.ProductID, catalog.ErrProductNotFound)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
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
		err := row.Scan(&product.ID, &product.Name, &product.Price, &product.Stock)
		return product, err
	})
	if err != nil {
		return nil, fmt.Errorf("select products: %w", err)
	}
	return products, nil
}
