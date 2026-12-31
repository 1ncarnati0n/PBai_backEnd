-- name: UpsertHiddenHolding :exec
INSERT INTO hidden_holdings (account_id, market, code, name, hidden_at) VALUES (?, ?, ?, ?, ?)
ON CONFLICT (account_id, market, code) DO UPDATE SET name = excluded.name;

-- name: DeleteHiddenHolding :execrows
DELETE FROM hidden_holdings WHERE account_id = ? AND market = ? AND code = ?;

-- name: ListHiddenHoldings :many
SELECT market, code, name FROM hidden_holdings WHERE account_id = ? ORDER BY market, code;
