-- +goose Up
CREATE TABLE avatar_uploads (
    id uuid PRIMARY KEY,
    user_id uuid NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    content_type text NOT NULL CHECK (content_type IN ('image/jpeg', 'image/png', 'image/webp')),
    size_bytes bigint NOT NULL CHECK (size_bytes > 0),
    created_at timestamptz NOT NULL DEFAULT clock_timestamp(),
    expires_at timestamptz NOT NULL,
    confirmed_at timestamptz,
    width integer CHECK (width > 0),
    height integer CHECK (height > 0),
    sha256 text CHECK (sha256 ~ '^[0-9a-f]{64}$'),
    cleaned_at timestamptz,
    CHECK (expires_at > created_at),
    CHECK ((confirmed_at IS NULL AND width IS NULL AND height IS NULL AND sha256 IS NULL)
        OR (confirmed_at IS NOT NULL AND width IS NOT NULL AND height IS NOT NULL AND sha256 IS NOT NULL))
);

CREATE INDEX avatar_uploads_owner_created_idx ON avatar_uploads (user_id, created_at);
CREATE INDEX avatar_uploads_cleanup_idx ON avatar_uploads (expires_at) WHERE cleaned_at IS NULL;

-- +goose Down
DROP TABLE avatar_uploads;
