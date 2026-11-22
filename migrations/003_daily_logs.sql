-- +goose Up
-- Durable per-user workout/meal logs, pushed from the Android app the same
-- way public_products/public_recipes are (see internal/handlers/sync.go).
-- local_id-keyed rather than date-keyed so multiple workouts/snacks per day
-- upsert cleanly instead of colliding.
CREATE TABLE workout_logs (
    user_id      UUID   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    local_id     BIGINT NOT NULL,
    date         DATE   NOT NULL,
    duration_min INT    NOT NULL,
    exercises    JSONB  NOT NULL,
    updated_at   TIMESTAMPTZ NOT NULL,
    deleted_at   TIMESTAMPTZ,
    PRIMARY KEY (user_id, local_id)
);

CREATE INDEX workout_logs_user_date_idx ON workout_logs (user_id, date DESC);

CREATE TABLE meal_logs (
    user_id     UUID   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    local_id    BIGINT NOT NULL,
    date        DATE   NOT NULL,
    meal        TEXT   NOT NULL,
    items       JSONB  NOT NULL,
    totals      JSONB  NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL,
    deleted_at  TIMESTAMPTZ,
    PRIMARY KEY (user_id, local_id)
);

CREATE INDEX meal_logs_user_date_idx ON meal_logs (user_id, date DESC);

-- +goose Down
DROP TABLE meal_logs;
DROP TABLE workout_logs;
