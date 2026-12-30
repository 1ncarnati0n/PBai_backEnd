-- +goose Up
CREATE TABLE candidate_reviews (
    id INTEGER PRIMARY KEY,
    candidate_id TEXT NOT NULL REFERENCES candidates(id),
    at TEXT NOT NULL,
    verdict TEXT NOT NULL CHECK (verdict IN ('study','hold','discard')),
    reason TEXT NOT NULL
) STRICT;

-- +goose Down
DROP TABLE candidate_reviews;
