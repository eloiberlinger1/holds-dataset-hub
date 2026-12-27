-- +goose Up
CREATE TABLE hold_type (
    name text PRIMARY KEY CHECK (name <> '' AND name = btrim(name))
);

CREATE TABLE vote (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    hold_id bigint NOT NULL REFERENCES hold,
    manufacturer text CHECK (manufacturer IS NULL OR manufacturer <> '' AND manufacturer = btrim(manufacturer)),
    model text CHECK (model IS NULL OR model <> '' AND model = btrim(model)),
    type text CHECK (type IS NULL OR type <> '' AND type = btrim(type)),
    size text CHECK (size IS NULL OR size <> '' AND size = btrim(size)),
    file_rating smallint CHECK (file_rating BETWEEN 1 AND 5), -- rating of the 3D file, only on votes of the old website
    imported boolean NOT NULL DEFAULT false, -- comes from votes.json of the old website, nobody owns it
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX vote_hold_id ON vote (hold_id);

-- +goose Down
DROP TABLE vote;
DROP TABLE hold_type;
