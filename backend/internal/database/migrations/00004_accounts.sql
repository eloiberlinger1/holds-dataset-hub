-- +goose Up
-- An account is a person who logged in with Hugging Face or Google. No email address is stored.
CREATE TABLE account (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name text NOT NULL CHECK (name <> '' AND name = btrim(name)),
    created_at timestamptz NOT NULL DEFAULT now()
);

-- One row per login of an account: the provider and its subject (the "sub" of the userinfo).
CREATE TABLE account_login (
    provider text NOT NULL CHECK (provider IN ('huggingface', 'google')),
    subject text NOT NULL CHECK (subject <> ''),
    account_id bigint NOT NULL REFERENCES account ON DELETE CASCADE,
    PRIMARY KEY (provider, subject)
);

-- A session is a browser that logged in. Only the hash of the token is stored.
CREATE TABLE session (
    token_hash bytea PRIMARY KEY,
    account_id bigint NOT NULL REFERENCES account ON DELETE CASCADE,
    expires_at timestamptz NOT NULL
);

ALTER TABLE vote ADD COLUMN account_id bigint REFERENCES account ON DELETE CASCADE;

-- One vote per account and hold. Imported votes have no account and stay unrestricted.
CREATE UNIQUE INDEX vote_hold_account ON vote (hold_id, account_id);

-- A vote is imported from the old website, cast by a visitor, or cast by an account, never more
-- than one of the three.
ALTER TABLE vote DROP CONSTRAINT vote_imported_or_visitor;
ALTER TABLE vote ADD CONSTRAINT vote_one_owner CHECK (
    (imported AND visitor_id IS NULL AND account_id IS NULL) OR
    (NOT imported AND visitor_id IS NOT NULL AND account_id IS NULL) OR
    (NOT imported AND visitor_id IS NULL AND account_id IS NOT NULL)
);

-- +goose Down
-- Votes of accounts cannot survive: the old constraint does not know about accounts.
DELETE FROM vote WHERE account_id IS NOT NULL;
ALTER TABLE vote DROP CONSTRAINT vote_one_owner;
ALTER TABLE vote ADD CONSTRAINT vote_imported_or_visitor CHECK (
    (imported AND visitor_id IS NULL) OR (NOT imported AND visitor_id IS NOT NULL)
);
DROP INDEX vote_hold_account;
ALTER TABLE vote DROP COLUMN account_id;
DROP TABLE session;
DROP TABLE account_login;
DROP TABLE account;
