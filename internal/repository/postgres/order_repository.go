package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/masesmirnov/express-orders/internal/order"
	"github.com/masesmirnov/express-orders/internal/outbox"
	"github.com/masesmirnov/express-orders/internal/telemetry"
)

const idempotencyKeyIndex = "orders_customer_id_idempotency_key_idx"

const insertOrderEvent = `INSERT INTO outbox (kind, key, payload, traceparent) VALUES ($1, $2, $3, $4)`

type OrderRepository struct {
	pool *pgxpool.Pool
}

func NewOrderRepository(pool *pgxpool.Pool) *OrderRepository {
	return &OrderRepository{pool: pool}
}

func (r *OrderRepository) Create(ctx context.Context, value order.Order) (order.Order, error) {
	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return order.Order{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	if value.ReservationID != "" {
		bought, err := json.Marshal(value.CartRemoval())
		if err != nil {
			return order.Order{}, fmt.Errorf("encode cart removal: %w", err)
		}
		tag, err := tx.Exec(ctx,
			`UPDATE outbox
			 SET kind = $3, key = $4, payload = $5
			 WHERE kind = $1 AND key = $2 AND attempts = 0`,
			outbox.KindReleaseReservation, value.ReservationID,
			outbox.KindRemoveFromCart, strconv.FormatInt(value.CustomerID, 10), bought,
		)
		if err != nil {
			return order.Order{}, fmt.Errorf("take over scheduled release: %w", err)
		}
		if tag.RowsAffected() == 0 {
			return order.Order{}, order.ErrReservationExpired
		}
	}

	err = tx.QueryRow(ctx,
		`INSERT INTO orders (customer_id, status, total_price, version, created_at, idempotency_key, reservation_id)
		 VALUES ($1, $2, $3, $4, $5, NULLIF($6, ''), NULLIF($7, '')::uuid)
		 RETURNING id`,
		value.CustomerID, value.Status, value.TotalPrice, value.Version, value.CreatedAt, value.IdempotencyKey, value.ReservationID,
	).Scan(&value.ID)

	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == idempotencyKeyIndex {
		return order.Order{}, order.ErrDuplicateRequest
	}
	if err != nil {
		return order.Order{}, fmt.Errorf("insert order: %w", err)
	}

	batch := &pgx.Batch{}
	for i, item := range value.Items {
		batch.Queue(
			`INSERT INTO order_items (order_id, position, product_id, name, quantity, price)
			 VALUES ($1, $2, NULLIF($3::bigint, 0), $4, $5, $6)`,
			value.ID, i+1, item.ProductID, item.Name, item.Quantity, item.Price,
		)
	}
	for _, change := range value.History {
		batch.Queue(
			`INSERT INTO order_status_history (order_id, status, changed_at)
			 VALUES ($1, $2, $3)`,
			value.ID, change.Status, change.ChangedAt,
		)
	}
	event, err := json.Marshal(value.LastEvent())
	if err != nil {
		return order.Order{}, fmt.Errorf("encode order event: %w", err)
	}
	batch.Queue(insertOrderEvent, outbox.KindOrderEvent, strconv.FormatInt(value.ID, 10), event, telemetry.TraceParent(ctx))
	if err := tx.SendBatch(ctx, batch).Close(); err != nil {
		return order.Order{}, fmt.Errorf("insert order items, history and event: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		return order.Order{}, fmt.Errorf("commit transaction: %w", err)
	}
	return value, nil
}

func (r *OrderRepository) GetByID(ctx context.Context, id int64) (order.Order, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT id, COALESCE(customer_id, 0), status, total_price, version, created_at, COALESCE(reservation_id::text, '')
		 FROM orders
		 WHERE id = $1`,
		id,
	)
	if err != nil {
		return order.Order{}, fmt.Errorf("select order: %w", err)
	}
	found, err := pgx.CollectExactlyOneRow(rows, scanOrder)
	if errors.Is(err, pgx.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if err != nil {
		return order.Order{}, fmt.Errorf("select order: %w", err)
	}

	items, err := r.items(ctx, []int64{id})
	if err != nil {
		return order.Order{}, err
	}
	found.Items = items[id]

	rows, err = r.pool.Query(ctx,
		`SELECT status, changed_at
		 FROM order_status_history
		 WHERE order_id = $1
		 ORDER BY id`,
		id,
	)
	if err != nil {
		return order.Order{}, fmt.Errorf("select status history: %w", err)
	}
	found.History, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (order.StatusChange, error) {
		var change order.StatusChange
		err := row.Scan(&change.Status, &change.ChangedAt)
		change.ChangedAt = change.ChangedAt.UTC()
		return change, err
	})
	if err != nil {
		return order.Order{}, fmt.Errorf("select status history: %w", err)
	}
	return found, nil
}

func (r *OrderRepository) GetByIdempotencyKey(ctx context.Context, customerID int64, key string) (order.Order, error) {
	var id int64
	err := r.pool.QueryRow(ctx,
		`SELECT id
		 FROM orders
		 WHERE customer_id = $1 AND idempotency_key = $2`,
		customerID, key,
	).Scan(&id)
	if errors.Is(err, pgx.ErrNoRows) {
		return order.Order{}, order.ErrOrderNotFound
	}
	if err != nil {
		return order.Order{}, fmt.Errorf("select order by idempotency key: %w", err)
	}

	found, err := r.GetByID(ctx, id)
	if err != nil {
		return order.Order{}, err
	}
	found.IdempotencyKey = key
	return found, nil
}

func (r *OrderRepository) List(ctx context.Context, filter order.ListFilter) ([]order.Order, error) {
	direction := "ASC"
	if filter.NewestFirst {
		direction = "DESC"
	}
	rows, err := r.pool.Query(ctx,
		`SELECT id, COALESCE(customer_id, 0), status, total_price, version, created_at, COALESCE(reservation_id::text, '')
		 FROM orders
		 WHERE ($1 = '' OR status = $1)
		   AND ($4::bigint = 0 OR customer_id = $4)
		 ORDER BY id `+direction+`
		 LIMIT $2 OFFSET $3`,
		string(filter.Status), filter.Limit, filter.Offset, filter.CustomerID,
	)
	if err != nil {
		return nil, fmt.Errorf("select orders: %w", err)
	}
	orders, err := pgx.CollectRows(rows, scanOrder)
	if err != nil {
		return nil, fmt.Errorf("select orders: %w", err)
	}

	ids := make([]int64, 0, len(orders))
	for _, found := range orders {
		ids = append(ids, found.ID)
	}
	items, err := r.items(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i := range orders {
		orders[i].Items = items[orders[i].ID]
	}
	return orders, nil
}

func (r *OrderRepository) Update(ctx context.Context, value order.Order) (order.Order, error) {
	if len(value.History) == 0 {
		return order.Order{}, errors.New("order has no status history")
	}
	last := value.History[len(value.History)-1]

	tx, err := r.pool.Begin(ctx)
	if err != nil {
		return order.Order{}, fmt.Errorf("begin transaction: %w", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()

	tag, err := tx.Exec(ctx,
		`UPDATE orders
		 SET status = $1, version = version + 1
		 WHERE id = $2 AND version = $3`,
		value.Status, value.ID, value.Version,
	)
	if err != nil {
		return order.Order{}, fmt.Errorf("update order: %w", err)
	}
	if tag.RowsAffected() == 0 {
		var exists bool
		err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM orders WHERE id = $1)`, value.ID).Scan(&exists)
		if err != nil {
			return order.Order{}, fmt.Errorf("check order: %w", err)
		}
		if !exists {
			return order.Order{}, order.ErrOrderNotFound
		}
		return order.Order{}, order.ErrConcurrentUpdate
	}

	_, err = tx.Exec(ctx,
		`INSERT INTO order_status_history (order_id, status, changed_at)
		 VALUES ($1, $2, $3)`,
		value.ID, last.Status, last.ChangedAt,
	)
	if err != nil {
		return order.Order{}, fmt.Errorf("insert status history: %w", err)
	}

	value.Version++
	event, err := json.Marshal(value.LastEvent())
	if err != nil {
		return order.Order{}, fmt.Errorf("encode order event: %w", err)
	}
	if _, err := tx.Exec(ctx, insertOrderEvent, outbox.KindOrderEvent, strconv.FormatInt(value.ID, 10), event, telemetry.TraceParent(ctx)); err != nil {
		return order.Order{}, fmt.Errorf("insert order event: %w", err)
	}

	if value.Status == order.StatusCancelled && value.ReservationID != "" {
		_, err = tx.Exec(ctx,
			`INSERT INTO outbox (kind, key, traceparent)
			 VALUES ($1, $2, $3)`,
			outbox.KindReleaseReservation, value.ReservationID, telemetry.TraceParent(ctx),
		)
		if err != nil {
			return order.Order{}, fmt.Errorf("insert reservation release: %w", err)
		}
	}

	if err := tx.Commit(ctx); err != nil {
		return order.Order{}, fmt.Errorf("commit transaction: %w", err)
	}
	return value, nil
}

func (r *OrderRepository) ScheduleRelease(ctx context.Context, reservationID string, after time.Duration) error {
	_, err := r.pool.Exec(ctx,
		`INSERT INTO outbox (kind, key, available_at, traceparent)
		 VALUES ($1, $2, now() + $3::interval, $4)`,
		outbox.KindReleaseReservation, reservationID, after, telemetry.TraceParent(ctx),
	)
	if err != nil {
		return fmt.Errorf("insert scheduled release: %w", err)
	}
	return nil
}

func (r *OrderRepository) DropRelease(ctx context.Context, reservationID string) error {
	_, err := r.pool.Exec(ctx,
		`DELETE FROM outbox
		 WHERE kind = $1 AND key = $2 AND attempts = 0`,
		outbox.KindReleaseReservation, reservationID,
	)
	if err != nil {
		return fmt.Errorf("delete scheduled release: %w", err)
	}
	return nil
}

func (r *OrderRepository) BoughtCartItems(ctx context.Context, customerID int64) ([]order.CartItem, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT payload
		 FROM outbox
		 WHERE kind = $1 AND key = $2`,
		outbox.KindRemoveFromCart, strconv.FormatInt(customerID, 10),
	)
	if err != nil {
		return nil, fmt.Errorf("select cart removals: %w", err)
	}
	removals, err := pgx.CollectRows(rows, pgx.RowTo[order.CartRemoval])
	if err != nil {
		return nil, fmt.Errorf("select cart removals: %w", err)
	}

	var bought []order.CartItem
	for _, removal := range removals {
		bought = append(bought, removal.Items...)
	}
	return bought, nil
}

func (r *OrderRepository) items(ctx context.Context, orderIDs []int64) (map[int64][]order.Item, error) {
	rows, err := r.pool.Query(ctx,
		`SELECT order_id, COALESCE(product_id, 0), name, quantity, price
		 FROM order_items
		 WHERE order_id = ANY($1)
		 ORDER BY order_id, position`,
		orderIDs,
	)
	if err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	defer rows.Close()

	items := make(map[int64][]order.Item, len(orderIDs))
	for rows.Next() {
		var orderID int64
		var item order.Item
		if err := rows.Scan(&orderID, &item.ProductID, &item.Name, &item.Quantity, &item.Price); err != nil {
			return nil, fmt.Errorf("scan order item: %w", err)
		}
		items[orderID] = append(items[orderID], item)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("select order items: %w", err)
	}
	return items, nil
}

func scanOrder(row pgx.CollectableRow) (order.Order, error) {
	var found order.Order
	err := row.Scan(&found.ID, &found.CustomerID, &found.Status, &found.TotalPrice, &found.Version, &found.CreatedAt, &found.ReservationID)
	found.CreatedAt = found.CreatedAt.UTC()
	return found, err
}
