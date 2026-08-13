-- +goose Up
-- Single-tenant for now: the AI endpoints in docs/backend-contract.md do not
-- carry user identity. Uniqueness on week_start alone is enough while there is
-- only one client hitting this backend.
CREATE TABLE plan_jobs (
    id           TEXT        PRIMARY KEY,     -- ULID
    week_start   DATE        NOT NULL UNIQUE,
    status       TEXT        NOT NULL,        -- pending | ready | failed
    request      JSONB       NOT NULL,
    result       JSONB,
    error        TEXT,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX plan_jobs_pending_idx ON plan_jobs (status, created_at)
    WHERE status = 'pending';

-- +goose Down
DROP TABLE plan_jobs;
