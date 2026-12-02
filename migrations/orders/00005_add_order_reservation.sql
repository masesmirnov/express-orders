-- +goose Up
ALTER TABLE orders ADD COLUMN reservation_id UUID;

CREATE UNIQUE INDEX orders_reservation_id_idx
    ON orders (reservation_id)
    WHERE reservation_id IS NOT NULL;

-- +goose Down
DROP INDEX orders_reservation_id_idx;
ALTER TABLE orders DROP COLUMN reservation_id;
