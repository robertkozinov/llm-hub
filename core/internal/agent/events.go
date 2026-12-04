package agent

import (
	"encoding/json"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// Events of the stream of POST /api/conversations/{id}/messages. Each goes out as one
// SSE "data:" line; type says which it is.
const (
	EventMessageStart     = "message.start"
	EventDelta            = "delta"
	EventToolCall         = "tool_call"
	EventApprovalRequired = "approval_required"
	EventToolResult       = "tool_result"
	EventMessageEnd       = "message.end"
	EventError            = "error"
	EventDone             = "done"
)

// Error codes the loop sends in the error event besides those of the providers.
const (
	CodeToolLimitReached = "tool_limit_reached"
)

type MessageStart struct {
	Type      string `json:"type"`
	MessageID int64  `json:"message_id"`
}

type Delta struct {
	Type      string `json:"type"`
	Content   string `json:"content,omitempty"`
	Reasoning string `json:"reasoning,omitempty"`
}

// ToolCallEvent is both tool_call and approval_required. Arguments are the JSON object
// the model wrote, or a JSON string when the model wrote broken JSON.
type ToolCallEvent struct {
	Type       string          `json:"type"`
	ToolCallID int64           `json:"tool_call_id"`
	Server     string          `json:"server"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
}

// ToolResult content is the MCP content array, also for denied and timeout.
type ToolResult struct {
	Type       string          `json:"type"`
	ToolCallID int64           `json:"tool_call_id"`
	Status     string          `json:"status"`
	Content    json.RawMessage `json:"content"`
}

type MessageEnd struct {
	Type         string     `json:"type"`
	MessageID    int64      `json:"message_id"`
	FinishReason *string    `json:"finish_reason"`
	Usage        *llm.Usage `json:"usage"`
}

type ErrorEvent struct {
	Type  string        `json:"type"`
	Error *llm.APIError `json:"error"`
}

type Done struct {
	Type string `json:"type"`
}
