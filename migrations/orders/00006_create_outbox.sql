-- +goose Up
CREATE TABLE outbox (
    id           BIGINT GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    kind         TEXT        NOT NULL CHECK (kind <> ''),
    key          TEXT        NOT NULL CHECK (key <> ''),
    payload      JSON        NOT NULL DEFAULT '{}',
    attempts     INTEGER     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    available_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX outbox_available_at_id_idx ON outbox (available_at, id);
CREATE INDEX outbox_kind_key_id_idx ON outbox (kind, key, id);

-- +goose Down
DROP TABLE outbox;
