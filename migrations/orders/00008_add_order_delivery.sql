-- +goose Up
ALTER TABLE orders
    ADD COLUMN delivery_price    BIGINT NOT NULL DEFAULT 0 CHECK (delivery_price >= 0),
    ADD COLUMN delivery_address  TEXT   NOT NULL DEFAULT '',
    ADD COLUMN delivery_entrance TEXT   NOT NULL DEFAULT '',
    ADD COLUMN delivery_floor    TEXT   NOT NULL DEFAULT '',
    ADD COLUMN delivery_comment  TEXT   NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE orders
    DROP COLUMN delivery_comment,
    DROP COLUMN delivery_floor,
    DROP COLUMN delivery_entrance,
    DROP COLUMN delivery_address,
    DROP COLUMN delivery_price;
