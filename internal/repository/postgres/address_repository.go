package postgres

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/order"
)

type AddressRepository struct {
	pool *pgxpool.Pool
}

func NewAddressRepository(pool *pgxpool.Pool) *AddressRepository {
	return &AddressRepository{pool: pool}
}

func (r *AddressRepository) Add(ctx context.Context, customerID int64, value order.Address) (order.Address, error) {
	err := r.pool.QueryRow(ctx,
		`INSERT INTO addresses (customer_id, label, line, entrance, floor)
		 SELECT $1, $2, $3, $4, $5
		 WHERE (SELECT count(*) FROM addresses WHERE customer_id = $1) < $6
		 RETURNING id`,
		customerID, value.Label, value.Line, value.Entrance, value.Floor, order.MaxAddresses,
	).Scan(&value.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return order.Address{}, order.ErrTooManyAddresses
	}
	if err != nil {
		return order.Address{}, fmt.Errorf("insert address: %w", err)
	}
	return value, nil
}

func (r *AddressRepository) Get(ctx context.Context, customerID, id int64) (order.Address, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, label, line, entrance, floor
		 FROM addresses
		 WHERE customer_id = $1 AND id = $2`,
		customerID, id,
	)
	if err != nil {
		return order.Address{}, fmt.Errorf("select address: %w", err)
	}
	found, err := pgx.CollectExactlyOneRow(rows, scanAddress)
	if errors.Is(err, pgx.ErrNoRows) {
		return order.Address{}, order.ErrAddressNotFound
	}
	if err != nil {
		return order.Address{}, fmt.Errorf("select address: %w", err)
	}
	return found, nil
}

func (r *AddressRepository) List(ctx context.Context, customerID int64) ([]order.Address, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, label, line, entrance, floor
		 FROM addresses
		 WHERE customer_id = $1
		 ORDER BY id`,
		customerID,
	)
	if err != nil {
		return nil, fmt.Errorf("select addresses: %w", err)
	}
	addresses, err := pgx.CollectRows(rows, scanAddress)
	if err != nil {
		return nil, fmt.Errorf("select addresses: %w", err)
	}
	return addresses, nil
}

func (r *AddressRepository) Delete(ctx context.Context, customerID, id int64) error {
	tag, err := r.pool.Exec(ctx,
		`DELETE FROM addresses WHERE customer_id = $1 AND id = $2`,
		customerID, id,
	)
	if err != nil {
		return fmt.Errorf("delete address: %w", err)
	}
	if tag.RowsAffected() == 0 {
		return order.ErrAddressNotFound
	}
	return nil
}

func scanAddress(row pgx.CollectableRow) (order.Address, error) {
	var found order.Address
	err := row.Scan(&found.ID, &found.Label, &found.Line, &found.Entrance, &found.Floor)
	return found, err
}
