-- +goose Up
CREATE TABLE user_google_identities (
    user_id    UUID PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    google_sub TEXT NOT NULL UNIQUE CHECK (google_sub <> ''),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE user_google_identities;
