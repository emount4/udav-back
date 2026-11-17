-- +goose Up

CREATE TABLE users (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 24 AND btrim(name) <> ''),
    bio text NOT NULL DEFAULT '' CHECK (char_length(bio) <= 100),
    avatar_asset_id uuid,
    rating integer NOT NULL CHECK (rating >= 0),
    created_at timestamptz NOT NULL DEFAULT now(),
    version bigint NOT NULL DEFAULT 1 CHECK (version > 0)
);

CREATE TABLE sessions (
    id uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at),
    revoked_at timestamptz CHECK (revoked_at >= created_at)
);

CREATE INDEX sessions_user_id_idx ON sessions (user_id);

-- Использованные хеши нужны до окончания сессии, чтобы обнаруживать повтор токена.
CREATE TABLE session_refresh_tokens (
    token_hash bytea PRIMARY KEY CHECK (octet_length(token_hash) = 32),
    session_id uuid NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
    issued_at timestamptz NOT NULL DEFAULT now(),
    used_at timestamptz CHECK (used_at >= issued_at)
);

CREATE INDEX session_refresh_tokens_session_id_idx ON session_refresh_tokens (session_id);
CREATE UNIQUE INDEX session_refresh_tokens_unused_idx
    ON session_refresh_tokens (session_id) WHERE used_at IS NULL;

-- Запись создаётся в одной транзакции с гостем, сессией и первым refresh-токеном.
CREATE TABLE guest_registrations (
    key_hash bytea PRIMARY KEY CHECK (octet_length(key_hash) = 32),
    session_id uuid NOT NULL UNIQUE REFERENCES sessions (id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL CHECK (expires_at > created_at)
);

CREATE INDEX guest_registrations_expires_at_idx ON guest_registrations (expires_at);

-- +goose Down

DROP TABLE guest_registrations;
DROP TABLE session_refresh_tokens;
DROP TABLE sessions;
DROP TABLE users;
