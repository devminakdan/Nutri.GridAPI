-- +goose Up
CREATE TABLE weight_logs (
    id          UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id     UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    weight_kg   DOUBLE PRECISION NOT NULL CHECK (weight_kg > 0 AND weight_kg <= 500),
    measured_at TIMESTAMPTZ NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX weight_logs_user_measured_idx
    ON weight_logs (user_id, measured_at DESC, created_at DESC);

-- +goose Down
DROP TABLE weight_logs;
