-- +goose Up
CREATE TABLE api_write_replays (
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    method text NOT NULL,
    route text NOT NULL,
    key uuid NOT NULL,
    fingerprint bytea NOT NULL CHECK (octet_length(fingerprint) = 32),
    http_status smallint CHECK (http_status BETWEEN 200 AND 299),
    response_body bytea,
    expires_at timestamptz NOT NULL,
    PRIMARY KEY (user_id, method, route, key),
    CHECK ((http_status IS NULL) = (response_body IS NULL))
);

CREATE INDEX api_write_replays_expires_at_idx ON api_write_replays (expires_at);

-- +goose Down
DROP TABLE api_write_replays;
