-- Request log fields of ADR 6 and ADR 8. provider and model are the names the
-- request used and are always written; model_id is set only when the model is in
-- the model table. A NULL cost means the price is unknown, not free.

-- +goose Up
ALTER TABLE request_log ADD COLUMN provider TEXT;
ALTER TABLE request_log ADD COLUMN model TEXT;
-- A removed gateway password keeps its rows: client still names it.
ALTER TABLE request_log ADD COLUMN gateway_token_id INTEGER REFERENCES gateway_token (id) ON DELETE SET NULL;
ALTER TABLE request_log ADD COLUMN stream INTEGER NOT NULL DEFAULT 0;
ALTER TABLE request_log ADD COLUMN cost_usd REAL;
ALTER TABLE request_log ADD COLUMN first_token_ms INTEGER;
ALTER TABLE request_log ADD COLUMN error_code TEXT;

-- latency_ms (from the first migration) is the total time of the request.

-- +goose Down
ALTER TABLE request_log DROP COLUMN error_code;
ALTER TABLE request_log DROP COLUMN first_token_ms;
ALTER TABLE request_log DROP COLUMN cost_usd;
ALTER TABLE request_log DROP COLUMN stream;
ALTER TABLE request_log DROP COLUMN gateway_token_id;
ALTER TABLE request_log DROP COLUMN model;
ALTER TABLE request_log DROP COLUMN provider;
