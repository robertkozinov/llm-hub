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

// Tool permissions (decision 7).
const (
	PermissionAsk   = "ask"
	PermissionAllow = "allow"
	PermissionDeny  = "deny"
)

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
//
// The integrations block (migration 00005) adds mcp_tool.available, mcp_tool.description
// and mcp_server.hidden: once it lands, add "AND t.available = 1 AND s.hidden = 0" and
// select t.description instead of the empty string.
func (d *DB) AgentTools(ctx context.Context) ([]AgentTool, error) {
	rows, err := d.db.QueryContext(ctx, `
		SELECT t.id, s.name, t.name, '', t.input_schema, t.permission
		FROM mcp_tool t JOIN mcp_server s ON s.id = t.server_id
		WHERE s.is_enabled = 1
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

func (d *DB) SetToolPermission(ctx context.Context, toolID int64, permission string) error {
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
