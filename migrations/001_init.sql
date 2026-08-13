-- +goose Up
CREATE EXTENSION IF NOT EXISTS pgcrypto;

CREATE TABLE users (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    handle       TEXT NOT NULL UNIQUE,
    token_hash   TEXT NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX users_handle_lower_idx ON users (lower(handle));

CREATE TABLE public_products (
    user_id           UUID   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    local_id          BIGINT NOT NULL,
    name              TEXT   NOT NULL,
    brand             TEXT,
    barcode           TEXT,
    kcal_per_100g     DOUBLE PRECISION NOT NULL,
    carbs_per_100g    DOUBLE PRECISION NOT NULL,
    protein_per_100g  DOUBLE PRECISION NOT NULL,
    fat_per_100g      DOUBLE PRECISION NOT NULL,
    updated_at        TIMESTAMPTZ NOT NULL,
    deleted_at        TIMESTAMPTZ,
    PRIMARY KEY (user_id, local_id)
);

CREATE INDEX public_products_user_updated_idx
    ON public_products (user_id, updated_at DESC);

CREATE TABLE public_recipes (
    user_id     UUID   NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    local_id    BIGINT NOT NULL,
    name        TEXT   NOT NULL,
    updated_at  TIMESTAMPTZ NOT NULL,
    deleted_at  TIMESTAMPTZ,
    PRIMARY KEY (user_id, local_id)
);

CREATE INDEX public_recipes_user_updated_idx
    ON public_recipes (user_id, updated_at DESC);

CREATE TABLE public_recipe_items (
    user_id            UUID   NOT NULL,
    recipe_local_id    BIGINT NOT NULL,
    seq                INT    NOT NULL,
    product_user_id    UUID   NOT NULL,
    product_local_id   BIGINT NOT NULL,
    grams              DOUBLE PRECISION NOT NULL,
    PRIMARY KEY (user_id, recipe_local_id, seq),
    FOREIGN KEY (user_id, recipe_local_id)
        REFERENCES public_recipes (user_id, local_id) ON DELETE CASCADE
);

-- +goose Down
DROP TABLE public_recipe_items;
DROP TABLE public_recipes;
DROP TABLE public_products;
DROP TABLE users;
