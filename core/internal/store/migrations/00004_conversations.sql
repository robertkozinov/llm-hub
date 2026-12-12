-- Chats of the GUI and llmhub chat, and the agent loop (ADR 13).
-- message.content is the whole message in the OpenAI format; role repeats it for queries.
-- Deleting a conversation deletes its messages and tool calls and clears
-- request_log.conversation_id in code: SQLite cannot add ON DELETE to a column.

-- +goose Up
ALTER TABLE conversation ADD COLUMN updated_at INTEGER NOT NULL DEFAULT 0;
ALTER TABLE conversation ADD COLUMN source TEXT NOT NULL DEFAULT 'gui' CHECK (source IN ('gui', 'cli'));
UPDATE conversation SET updated_at = created_at;

-- call_id is the id the model gave the call ("call_..."), which the tool message answers.
ALTER TABLE tool_call ADD COLUMN call_id TEXT;
ALTER TABLE tool_call ADD COLUMN created_at INTEGER NOT NULL DEFAULT 0;

CREATE INDEX conversation_updated ON conversation (updated_at, id);
CREATE INDEX message_conversation ON message (conversation_id, id);
CREATE INDEX tool_call_message ON tool_call (message_id);
CREATE INDEX request_log_conversation ON request_log (conversation_id);

-- +goose Down
DROP INDEX request_log_conversation;
DROP INDEX tool_call_message;
DROP INDEX message_conversation;
DROP INDEX conversation_updated;
ALTER TABLE tool_call DROP COLUMN created_at;
ALTER TABLE tool_call DROP COLUMN call_id;
ALTER TABLE conversation DROP COLUMN source;
ALTER TABLE conversation DROP COLUMN updated_at;
