-- +goose Up
-- Holdings the user leaves out of an account's figures. Applied on read; stored
-- snapshots do not change. The name stays known after the security is sold.
CREATE TABLE hidden_holdings (
    account_id TEXT NOT NULL REFERENCES accounts (id),
    market     TEXT NOT NULL CHECK (market IN ('KR', 'US')),
    code       TEXT NOT NULL CHECK (code = upper(code)),
    name       TEXT NOT NULL,
    hidden_at  TEXT NOT NULL,
    PRIMARY KEY (account_id, market, code)
) STRICT;

-- +goose Down
DROP TABLE hidden_holdings;
