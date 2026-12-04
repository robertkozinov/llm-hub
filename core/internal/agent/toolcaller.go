// Package agent is the agent loop of our own chats (plan of block 2, decision 1).
package agent

import (
	"context"
	"encoding/json"
)

// ToolCaller runs a tool of an MCP server. content is the MCP content array of the
// result; isError is the tool's own failure, which goes back to the model, while err
// is a failure to call the tool at all.
type ToolCaller interface {
	CallTool(ctx context.Context, server, tool string, args json.RawMessage) (content json.RawMessage, isError bool, err error)
}
