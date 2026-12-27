-- +goose Up
-- What a maintainer decided about a hold: all four values at once, NULL means unknown. It replaces the values of the
-- dataset. A hold without a row keeps them.
CREATE TABLE identification (
    hold_id bigint PRIMARY KEY REFERENCES hold,
    manufacturer text CHECK (manufacturer <> '' AND manufacturer = btrim(manufacturer)),
    model text CHECK (model <> '' AND model = btrim(model)),
    type text CHECK (type <> '' AND type = btrim(type)),
    size text CHECK (size <> '' AND size = btrim(size)),
    confirmed_by bigint REFERENCES account ON DELETE SET NULL,
    confirmed_at timestamptz NOT NULL DEFAULT now()
);

-- Answers that nobody should see, such as insults. The votes stay, but they are not shown or counted.
CREATE TABLE hidden_answer (
    field text NOT NULL CHECK (field IN ('manufacturer', 'model', 'type', 'size')),
    value text NOT NULL CHECK (value <> ''), -- in lower case
    PRIMARY KEY (field, value)
);

-- +goose Down
DROP TABLE hidden_answer;
DROP TABLE identification;
