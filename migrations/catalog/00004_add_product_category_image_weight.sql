-- +goose Up
ALTER TABLE products
    ADD COLUMN category TEXT NOT NULL DEFAULT '',
    ADD COLUMN image    TEXT NOT NULL DEFAULT '',
    ADD COLUMN weight   TEXT NOT NULL DEFAULT '';

-- +goose Down
ALTER TABLE products
    DROP COLUMN category,
    DROP COLUMN image,
    DROP COLUMN weight;
