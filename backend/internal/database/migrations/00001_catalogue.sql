-- +goose Up
CREATE TABLE manufacturer (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (name <> '' AND name = btrim(name)),
    created_at timestamptz NOT NULL DEFAULT now()
);
-- "Flathold" and "FlatHold" are the same brand.
CREATE UNIQUE INDEX manufacturer_name_key ON manufacturer (lower(name));

-- The holds that are published on Hugging Face.
CREATE TABLE hold (
    id bigint PRIMARY KEY CHECK (id > 0), -- 31 is the folder 0000000031
    metadata jsonb NOT NULL CHECK (jsonb_typeof(metadata) = 'object'), -- its metadata.json
    synced_at timestamptz NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE hold;
DROP TABLE manufacturer;
