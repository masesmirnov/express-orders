-- +goose Up
ALTER TABLE orders ADD COLUMN idempotency_key TEXT CHECK (char_length(idempotency_key) BETWEEN 1 AND 128);

CREATE UNIQUE INDEX orders_customer_id_idempotency_key_idx
    ON orders (customer_id, idempotency_key)
    WHERE idempotency_key IS NOT NULL;

-- +goose Down
DROP INDEX orders_customer_id_idempotency_key_idx;
ALTER TABLE orders DROP COLUMN idempotency_key;
