-- Integrations service data (ADR 9, plan of block 2): MCP server state reported
-- by the service, tool descriptions, local model download progress.

-- +goose Up
-- hidden: removed by the user but kept, because tool_call rows point at its tools.
ALTER TABLE mcp_server ADD COLUMN status TEXT NOT NULL DEFAULT 'stopped'
    CHECK (status IN ('running', 'stopped', 'error'));
ALTER TABLE mcp_server ADD COLUMN last_error TEXT;
ALTER TABLE mcp_server ADD COLUMN hidden INTEGER NOT NULL DEFAULT 0;

-- available = 0: the server no longer lists the tool; the row stays for tool_call.
ALTER TABLE mcp_tool ADD COLUMN description TEXT;
ALTER TABLE mcp_tool ADD COLUMN available INTEGER NOT NULL DEFAULT 1;
CREATE UNIQUE INDEX mcp_tool_server_name ON mcp_tool (server_id, name);

-- progress is 0..1 while downloading. A model is one per (hf_repo, quantization);
-- NULL quantization is the repository's default, so the key uses ''.
ALTER TABLE local_model ADD COLUMN progress REAL;
ALTER TABLE local_model ADD COLUMN error TEXT;
CREATE UNIQUE INDEX local_model_repo_quant ON local_model (hf_repo, coalesce(quantization, ''));

-- +goose Down
DROP INDEX local_model_repo_quant;
ALTER TABLE local_model DROP COLUMN error;
ALTER TABLE local_model DROP COLUMN progress;
DROP INDEX mcp_tool_server_name;
ALTER TABLE mcp_tool DROP COLUMN available;
ALTER TABLE mcp_tool DROP COLUMN description;
ALTER TABLE mcp_server DROP COLUMN hidden;
ALTER TABLE mcp_server DROP COLUMN last_error;
ALTER TABLE mcp_server DROP COLUMN status;
