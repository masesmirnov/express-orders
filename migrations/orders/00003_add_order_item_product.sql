-- +goose Up
ALTER TABLE order_items ADD COLUMN product_id BIGINT CHECK (product_id > 0);

-- +goose Down
ALTER TABLE order_items DROP COLUMN product_id;
