-- Account directory shared by every title, and its social lists.
-- Upstream also asked for an e-mail address and a date of birth at account
-- creation; Sol does not store them.

CREATE TABLE accounts (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    name          text NOT NULL,
    name_key      text COLLATE "C" NOT NULL UNIQUE, -- lower-case name
    handle        text NOT NULL,
    handle_key    text COLLATE "C" NOT NULL UNIQUE, -- lower-case chat handle
    salt          bytea NOT NULL,
    password_hash bytea NOT NULL,                   -- scrypt N=16384 r=8 p=1, 32 bytes
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_login_at timestamptz
);

CREATE TABLE friends (
    owner      bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    friend     bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner, friend)
);

CREATE TABLE ignores (
    owner      bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    ignored    bigint NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (owner, ignored)
);
