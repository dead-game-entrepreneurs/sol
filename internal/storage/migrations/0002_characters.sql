-- Network characters (Return to Arms), per title and account. The data column
-- is the client's RLEZ-compressed blob, stored as received.

CREATE TABLE characters (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY CHECK (id <= 4294967295),
    title      text NOT NULL,
    account_id bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    meta       bytea NOT NULL,
    data       bytea NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now(),
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX characters_owner ON characters (title, account_id, id);
