package agent

import (
	"context"
	"encoding/json"
)

// ToolCaller runs a tool of an MCP server. The integrations client (:4100) implements
// it, filling in the server's command and env; tests use a fake.
type ToolCaller interface {
	// content is the MCP content array; isError is the tool's own failure, which the
	// model gets as the result. err means the call did not happen or broke off.
	CallTool(ctx context.Context, server, tool string, args json.RawMessage) (content json.RawMessage, isError bool, err error)
}
