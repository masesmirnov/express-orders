-- +goose Up
CREATE TABLE users (
    id            BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    login         TEXT        NOT NULL UNIQUE CHECK (char_length(login) BETWEEN 3 AND 64),
    password_hash TEXT        NOT NULL,
    role          TEXT        NOT NULL CHECK (role IN ('customer', 'operator')),
    created_at    TIMESTAMPTZ NOT NULL
);

ALTER TABLE orders ADD COLUMN customer_id BIGINT REFERENCES users (id);

CREATE INDEX orders_customer_id_id_idx ON orders (customer_id, id);

-- +goose Down
DROP INDEX orders_customer_id_id_idx;
ALTER TABLE orders DROP COLUMN customer_id;
DROP TABLE users;
