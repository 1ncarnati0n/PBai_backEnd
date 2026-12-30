-- +goose Up
-- Each capture retains its ID and clock. Identical series can share immutable rows.
CREATE TABLE bar_payloads (
    set_id TEXT PRIMARY KEY REFERENCES bar_sets(id),
    digest TEXT NOT NULL,
    owner TEXT NOT NULL REFERENCES bar_sets(id)
) STRICT;
CREATE INDEX bar_payload_digest ON bar_payloads(digest);
CREATE TABLE bar_pairs (
    adjusted_id TEXT PRIMARY KEY REFERENCES bar_sets(id),
    raw_id TEXT NOT NULL UNIQUE REFERENCES bar_sets(id)
) STRICT;

-- +goose Down
INSERT INTO bars SELECT p.set_id,b.trade_date,b.open,b.high,b.low,b.close,b.volume
FROM bar_payloads p JOIN bars b ON b.set_id=p.owner WHERE p.set_id<>p.owner;
DROP TABLE bar_pairs;
DROP TABLE bar_payloads;
