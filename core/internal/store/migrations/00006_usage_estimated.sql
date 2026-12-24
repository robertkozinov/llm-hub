-- 1: the stream was interrupted before the provider reported its usage, so the token
-- counts, and the cost made of them, are the gateway's estimate (ADR 18).

-- +goose Up
ALTER TABLE request_log ADD COLUMN usage_estimated INTEGER NOT NULL DEFAULT 0;

-- +goose Down
ALTER TABLE request_log DROP COLUMN usage_estimated;
