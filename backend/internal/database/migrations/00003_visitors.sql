-- +goose Up
-- A visitor is a browser without an account, identified only by the hash of a random token.
CREATE TABLE visitor (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    token_hash bytea NOT NULL UNIQUE,
    created_at timestamptz NOT NULL DEFAULT now()
);

ALTER TABLE vote ADD COLUMN visitor_id bigint REFERENCES visitor ON DELETE CASCADE;

-- One vote per visitor and hold. Imported votes have no visitor and stay unrestricted.
CREATE UNIQUE INDEX vote_hold_visitor ON vote (hold_id, visitor_id);

-- A vote is either imported from the old website or cast by a visitor, never both.
-- The next migration adds accounts to this check.
ALTER TABLE vote ADD CONSTRAINT vote_imported_or_visitor CHECK (
    (imported AND visitor_id IS NULL) OR (NOT imported AND visitor_id IS NOT NULL)
);

-- +goose Down
ALTER TABLE vote DROP CONSTRAINT vote_imported_or_visitor;
DROP INDEX vote_hold_visitor;
ALTER TABLE vote DROP COLUMN visitor_id;
DROP TABLE visitor;
