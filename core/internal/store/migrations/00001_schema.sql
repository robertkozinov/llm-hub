-- The schema from figure 4 of the report, as designed (ADR 8).
-- Time is Unix milliseconds in UTC, booleans are 0/1.

-- +goose Up
CREATE TABLE provider (
    id           INTEGER PRIMARY KEY,
    code         TEXT    NOT NULL UNIQUE,
    name         TEXT    NOT NULL,
    kind         TEXT    NOT NULL CHECK (kind IN ('cloud', 'local')),
    base_url     TEXT    NOT NULL,
    keychain_ref TEXT,
    is_enabled   INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE model (
    id             INTEGER PRIMARY KEY,
    provider_id    INTEGER NOT NULL REFERENCES provider (id),
    model_name     TEXT    NOT NULL UNIQUE,
    display_name   TEXT,
    context_length INTEGER
);

CREATE TABLE local_model (
    id           INTEGER PRIMARY KEY,
    model_id     INTEGER NOT NULL UNIQUE REFERENCES model (id),
    hf_repo      TEXT    NOT NULL,
    quantization TEXT,
    size_bytes   INTEGER,
    status       TEXT    NOT NULL
);

CREATE TABLE skill (
    id          INTEGER PRIMARY KEY,
    name        TEXT    NOT NULL UNIQUE,
    description TEXT,
    prompt      TEXT    NOT NULL,
    updated_at  INTEGER NOT NULL
);

CREATE TABLE conversation (
    id         INTEGER PRIMARY KEY,
    model_id   INTEGER NOT NULL REFERENCES model (id),
    skill_id   INTEGER REFERENCES skill (id),
    title      TEXT,
    created_at INTEGER NOT NULL
);

CREATE TABLE message (
    id              INTEGER PRIMARY KEY,
    conversation_id INTEGER NOT NULL REFERENCES conversation (id),
    role            TEXT    NOT NULL,
    content         TEXT,
    created_at      INTEGER NOT NULL
);

CREATE TABLE mcp_catalog_entry (
    id             INTEGER PRIMARY KEY,
    registry_name  TEXT    NOT NULL UNIQUE,
    version        TEXT,
    description    TEXT,
    package_type   TEXT    CHECK (package_type IN ('npm', 'pypi', 'remote')),
    run_config     TEXT,
    is_recommended INTEGER NOT NULL DEFAULT 0,
    fetched_at     INTEGER NOT NULL
);

-- catalog_entry_id is optional: a server may be added by hand.
CREATE TABLE mcp_server (
    id               INTEGER PRIMARY KEY,
    name             TEXT    NOT NULL UNIQUE,
    catalog_entry_id INTEGER REFERENCES mcp_catalog_entry (id),
    transport        TEXT    NOT NULL CHECK (transport IN ('stdio', 'http')),
    command_or_url   TEXT    NOT NULL,
    is_enabled       INTEGER NOT NULL DEFAULT 1
);

CREATE TABLE mcp_tool (
    id           INTEGER PRIMARY KEY,
    server_id    INTEGER NOT NULL REFERENCES mcp_server (id),
    name         TEXT    NOT NULL,
    input_schema TEXT,
    permission   TEXT    NOT NULL DEFAULT 'ask' CHECK (permission IN ('ask', 'allow', 'deny'))
);

CREATE TABLE tool_call (
    id         INTEGER PRIMARY KEY,
    message_id INTEGER NOT NULL REFERENCES message (id),
    tool_id    INTEGER NOT NULL REFERENCES mcp_tool (id),
    arguments  TEXT,
    result     TEXT,
    decision   TEXT    CHECK (decision IN ('once', 'always', 'deny', 'auto')),
    status     TEXT    NOT NULL
);

-- conversation_id is optional: requests from third-party programs belong to no conversation.
CREATE TABLE request_log (
    id                INTEGER PRIMARY KEY,
    model_id          INTEGER REFERENCES model (id),
    conversation_id   INTEGER REFERENCES conversation (id),
    client            TEXT,
    prompt_tokens     INTEGER,
    completion_tokens INTEGER,
    latency_ms        INTEGER,
    status_code       INTEGER,
    created_at        INTEGER NOT NULL
);

CREATE INDEX request_log_created_at ON request_log (created_at);
CREATE INDEX request_log_model_id ON request_log (model_id);

-- +goose Down
DROP TABLE request_log;
DROP TABLE tool_call;
DROP TABLE mcp_tool;
DROP TABLE mcp_server;
DROP TABLE mcp_catalog_entry;
DROP TABLE message;
DROP TABLE conversation;
DROP TABLE skill;
DROP TABLE local_model;
DROP TABLE model;
DROP TABLE provider;
