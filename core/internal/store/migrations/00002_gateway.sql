-- Gateway changes of ADR 8: provider timeouts, model catalog fields,
-- gateway passwords and settings. NULL means "not set by the user" or "unknown".

-- +goose Up
ALTER TABLE provider ADD COLUMN is_builtin INTEGER NOT NULL DEFAULT 0;
ALTER TABLE provider ADD COLUMN first_byte_timeout_ms INTEGER;
ALTER TABLE provider ADD COLUMN idle_timeout_ms INTEGER;

-- SQLite cannot change a constraint, so model is rebuilt: model_name becomes
-- unique per provider instead of globally. foreign_keys cannot be switched off
-- inside the migration transaction; deferring the checks to COMMIT lets the old
-- table go while local_model, conversation and request_log still name it.
-- Models are never deleted (ADR 11), so there is no ON DELETE CASCADE.
PRAGMA defer_foreign_keys = ON;

CREATE TABLE model_new (
    id               INTEGER PRIMARY KEY,
    provider_id      INTEGER NOT NULL REFERENCES provider (id),
    model_name       TEXT    NOT NULL,
    display_name     TEXT,
    context_length   INTEGER,
    kind             TEXT,
    max_output       INTEGER,
    input_price      REAL, -- USD per 1M tokens, as in models.dev
    output_price     REAL,
    cache_read_price REAL,
    tool_call        INTEGER,
    reasoning        INTEGER,
    attachment       INTEGER,
    deprecated       INTEGER NOT NULL DEFAULT 0,
    favorite         INTEGER NOT NULL DEFAULT 0,
    available        INTEGER NOT NULL DEFAULT 1,
    UNIQUE (provider_id, model_name)
);
INSERT INTO model_new (id, provider_id, model_name, display_name, context_length)
SELECT id, provider_id, model_name, display_name, context_length FROM model;
DROP TABLE model;
ALTER TABLE model_new RENAME TO model;

-- Only the hash is stored; prefix is the start of the password, shown by tokens list.
CREATE TABLE gateway_token (
    id         INTEGER PRIMARY KEY,
    name       TEXT    NOT NULL UNIQUE,
    hash       TEXT    NOT NULL UNIQUE,
    prefix     TEXT    NOT NULL,
    created_at INTEGER NOT NULL
);

-- Values are Go duration strings ("5m"); a missing row means the default from code.
CREATE TABLE setting (
    key   TEXT PRIMARY KEY,
    value TEXT NOT NULL
);

-- +goose Down
DROP TABLE setting;
DROP TABLE gateway_token;

PRAGMA defer_foreign_keys = ON;
CREATE TABLE model_old (
    id             INTEGER PRIMARY KEY,
    provider_id    INTEGER NOT NULL REFERENCES provider (id),
    model_name     TEXT    NOT NULL UNIQUE,
    display_name   TEXT,
    context_length INTEGER
);
INSERT INTO model_old (id, provider_id, model_name, display_name, context_length)
SELECT id, provider_id, model_name, display_name, context_length FROM model;
DROP TABLE model;
ALTER TABLE model_old RENAME TO model;

ALTER TABLE provider DROP COLUMN idle_timeout_ms;
ALTER TABLE provider DROP COLUMN first_byte_timeout_ms;
ALTER TABLE provider DROP COLUMN is_builtin;
