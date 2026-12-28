-- +goose Up
CREATE TABLE capture_runs (
    id INTEGER PRIMARY KEY,
    recorded TEXT NOT NULL,
    state TEXT NOT NULL CHECK(state IN ('ok','failed','incomplete')),
    detail TEXT NOT NULL,
    attempts INTEGER NOT NULL
) STRICT;

CREATE TABLE investment_notes (
    id TEXT PRIMARY KEY,
    snapshot_id TEXT NOT NULL REFERENCES snapshots(id),
    bar_set_id TEXT NOT NULL REFERENCES bar_sets(id),
    created TEXT NOT NULL,
    reason TEXT NOT NULL,
    review_condition TEXT NOT NULL,
    review_date TEXT NOT NULL,
    reviewed TEXT
) STRICT;
CREATE INDEX notes_snapshot ON investment_notes(snapshot_id, created);

-- +goose Down
DROP TABLE investment_notes;
DROP TABLE capture_runs;
