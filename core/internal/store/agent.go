package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

var ErrToolCallNotFound = errors.New("tool call not found")

// AgentTool is an MCP tool the agent loop may offer to a model.
type AgentTool struct {
	ID          int64
	Server      string
	Name        string
	Description string
	InputSchema json.RawMessage // nil when the server gave none
	Permission  string
}

// AgentTools returns the tools of enabled MCP servers, denied ones too: the model is
// not offered them, but a call to one still gets a refusal. Ordered by server and tool.
// Tools a server no longer has and hidden servers are left out (ADR 13).
func (d *DB) AgentTools(ctx context.Context) ([]AgentTool, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT t.id, s.name, t.name, COALESCE(t.description, ''), t.input_schema, t.permission
		FROM mcp_tool t JOIN mcp_server s ON s.id = t.server_id
		WHERE s.is_enabled = 1 AND s.hidden = 0 AND t.available = 1
		ORDER BY s.name, t.name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []AgentTool
	for rows.Next() {
		var t AgentTool
		var schema *string
		if err := rows.Scan(&t.ID, &t.Server, &t.Name, &t.Description, &schema, &t.Permission); err != nil {
			return nil, err
		}
		if schema != nil {
			t.InputSchema = json.RawMessage(*schema)
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

// ToolPermission reads the permission at the moment of the call: the user may have
// changed it while the model was thinking.
func (d *DB) ToolPermission(ctx context.Context, toolID int64) (string, error) {
	var p string
	err := d.db.QueryRowContext(ctx, `SELECT permission FROM mcp_tool WHERE id = ?`, toolID).Scan(&p)
	return p, err
}

// SetToolPermissionByID is the "always" decision of the agent loop.
func (d *DB) SetToolPermissionByID(ctx context.Context, toolID int64, permission string) error {
	_, err := d.db.ExecContext(ctx, `UPDATE mcp_tool SET permission = ? WHERE id = ?`, permission, toolID)
	return err
}

// Statuses of a tool call. pending: waiting for the user's decision.
const (
	ToolCallPending = "pending"
	ToolCallOK      = "ok"
	ToolCallError   = "error"
	ToolCallDenied  = "denied"
	ToolCallTimeout = "timeout"
)

func (d *DB) AddToolCall(ctx context.Context, messageID, toolID int64, callID, arguments string) (int64, error) {
	var id int64
	err := d.db.QueryRowContext(ctx, `
		INSERT INTO tool_call (message_id, tool_id, call_id, arguments, status, created_at)
		VALUES (?, ?, ?, ?, ?, ?) RETURNING id`,
		messageID, toolID, nullString(callID), arguments, ToolCallPending, time.Now().UnixMilli()).Scan(&id)
	return id, err
}

// FinishToolCall stores the outcome. decision is once, always or deny from the user,
// auto when the permission decided, or empty when nobody did; result is the MCP content.
func (d *DB) FinishToolCall(ctx context.Context, id int64, status, decision string, result json.RawMessage) error {
	_, err := d.db.ExecContext(ctx, `UPDATE tool_call SET status = ?, decision = ?, result = ? WHERE id = ?`,
		status, nullString(decision), string(result), id)
	return err
}

func (d *DB) ToolCallStatus(ctx context.Context, id int64) (string, error) {
	var status string
	err := d.db.QueryRowContext(ctx, `SELECT status FROM tool_call WHERE id = ?`, id).Scan(&status)
	if errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("tool call %d: %w", id, ErrToolCallNotFound)
	}
	return status, err
}

// ToolCall is a row of the tool call journal, for reading a conversation back.
type ToolCall struct {
	ID        int64
	MessageID int64 // the assistant message that made the call
	CallID    string
	Server    string
	Tool      string
	Arguments string
	Status    string
	Decision  string
	Result    json.RawMessage // nil while pending
	CreatedAt time.Time
}

// ConversationToolCalls returns the calls of every message of the conversation in
// the order they were made. Hidden servers and gone tools are kept: it is history.
func (d *DB) ConversationToolCalls(ctx context.Context, conversationID int64) ([]ToolCall, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT tc.id, tc.message_id, coalesce(tc.call_id, ''), s.name, t.name, coalesce(tc.arguments, ''),
			tc.status, coalesce(tc.decision, ''), tc.result, tc.created_at
		FROM tool_call tc
		JOIN message m ON m.id = tc.message_id
		JOIN mcp_tool t ON t.id = tc.tool_id
		JOIN mcp_server s ON s.id = t.server_id
		WHERE m.conversation_id = ?
		ORDER BY tc.id`, conversationID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ToolCall
	for rows.Next() {
		var c ToolCall
		var result *string
		var created int64
		if err := rows.Scan(&c.ID, &c.MessageID, &c.CallID, &c.Server, &c.Tool, &c.Arguments,
			&c.Status, &c.Decision, &result, &created); err != nil {
			return nil, err
		}
		if result != nil {
			c.Result = json.RawMessage(*result)
		}
		c.CreatedAt = time.UnixMilli(created)
		out = append(out, c)
	}
	return out, rows.Err()
}
