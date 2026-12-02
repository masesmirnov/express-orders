-- +goose Up
CREATE TABLE reservations (
    id          UUID PRIMARY KEY,
    status      TEXT        NOT NULL CHECK (status IN ('active', 'released')),
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at TIMESTAMPTZ
);

CREATE TABLE reservation_items (
    reservation_id UUID    NOT NULL REFERENCES reservations (id) ON DELETE CASCADE,
    product_id     BIGINT  NOT NULL REFERENCES products (id),
    name           TEXT    NOT NULL,
    price          BIGINT  NOT NULL CHECK (price > 0),
    quantity       INTEGER NOT NULL CHECK (quantity > 0),
    PRIMARY KEY (reservation_id, product_id)
);

-- +goose Down
DROP TABLE reservation_items;
DROP TABLE reservations;
