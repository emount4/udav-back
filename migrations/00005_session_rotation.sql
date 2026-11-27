-- +goose Up
ALTER TABLE sessions
    ADD COLUMN client text CHECK (client IN ('android', 'web'));

ALTER TABLE session_refresh_tokens
    ADD COLUMN rotation_key_hash bytea CHECK (
        rotation_key_hash IS NULL OR (octet_length(rotation_key_hash) = 32 AND used_at IS NOT NULL)
    );

CREATE UNIQUE INDEX session_refresh_tokens_rotation_key_idx
    ON session_refresh_tokens (session_id, rotation_key_hash)
    WHERE rotation_key_hash IS NOT NULL;

-- +goose Down
DROP INDEX session_refresh_tokens_rotation_key_idx;
ALTER TABLE session_refresh_tokens DROP COLUMN rotation_key_hash;
ALTER TABLE sessions DROP COLUMN client;
