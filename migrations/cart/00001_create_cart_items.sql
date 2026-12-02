-- +goose Up
CREATE TABLE cart_items (
    user_id    BIGINT      NOT NULL CHECK (user_id > 0),
    product_id BIGINT      NOT NULL CHECK (product_id > 0),
    quantity   INTEGER     NOT NULL CHECK (quantity BETWEEN 1 AND 99),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, product_id)
);

-- +goose Down
DROP TABLE cart_items;
