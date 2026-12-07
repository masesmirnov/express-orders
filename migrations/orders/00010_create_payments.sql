-- +goose Up
CREATE TABLE payments (
    order_id         BIGINT      PRIMARY KEY REFERENCES orders (id),
    id               TEXT        NOT NULL UNIQUE,
    status           TEXT        NOT NULL,
    amount           BIGINT      NOT NULL CHECK (amount > 0),
    confirmation_url TEXT        NOT NULL,
    updated_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE payments;
