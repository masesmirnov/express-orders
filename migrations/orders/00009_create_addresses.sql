-- +goose Up
CREATE TABLE addresses (
    id          BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    customer_id BIGINT NOT NULL REFERENCES users (id),
    label       TEXT   NOT NULL,
    line        TEXT   NOT NULL CHECK (line <> ''),
    entrance    TEXT   NOT NULL,
    floor       TEXT   NOT NULL
);

CREATE INDEX addresses_customer_id_id_idx ON addresses (customer_id, id);

-- +goose Down
DROP TABLE addresses;
