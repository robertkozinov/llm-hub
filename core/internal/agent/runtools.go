package agent

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// decisionAuto marks a call the tool's permission decided, without asking.
const decisionAuto = "auto"

// runTools answers every call of the message, even when the turn stops on the way:
// providers reject a history whose tool calls have no results.
func (t *turn) runTools(msgID int64, calls []llm.ToolCall) (stop bool, err error) {
	limit := cmp.Or(t.ToolCallLimit, defaults.AgentToolCallLimit)
	for _, call := range calls {
		switch {
		case stop:
			err = t.answerCall(call, "The tool was not called: the turn was stopped.")
		case t.calls >= limit:
			stop = true
			t.fail(&llm.APIError{
				HTTPStatus: http.StatusBadRequest,
				Message:    fmt.Sprintf("the model made %d tool calls for one message, the most allowed", limit),
				Type:       "invalid_request_error",
				Code:       CodeToolLimitReached,
			})
			err = t.answerCall(call, "The tool was not called: the limit of tool calls for one message is reached.")
		default:
			t.calls++
			stop, err = t.runTool(msgID, call)
		}
		if err != nil {
			return true, err
		}
	}
	return stop, nil
}

// answerCall answers a call the loop did not run. It has no tool_call row: either the
// tool is unknown or the call never started, so the client gets no events for it.
func (t *turn) answerCall(call llm.ToolCall, text string) error {
	_, err := t.save(toolMessage(call.ID, text))
	return err
}

func toolMessage(callID, text string) llm.Message {
	return llm.Message{Role: "tool", ToolCallID: callID, Content: llm.Content{Text: &text}}
}

// runTool runs one call: permission, approval, the call itself, and the result for
// the model and the client. stop is true when the client left on the way.
func (t *turn) runTool(msgID int64, call llm.ToolCall) (stop bool, err error) {
	name := ""
	args := ""
	if call.Function != nil {
		name, args = call.Function.Name, call.Function.Arguments
	}
	tool, ok := t.tools.byName[name]
	if !ok {
		return false, t.answerCall(call, fmt.Sprintf("Unknown tool %q.", name))
	}
	if strings.TrimSpace(args) == "" {
		args = "{}"
	}
	valid := json.Valid([]byte(args))
	eventArgs := EventArguments(args)

	id, err := t.DB.AddToolCall(t.store, msgID, tool.ID, call.ID, args)
	if err != nil {
		return true, err
	}
	ev := ToolCallEvent{Type: EventToolCall, ToolCallID: id, Server: tool.Server, Tool: tool.Name, Arguments: eventArgs}
	t.emit(ev)

	status, decision, result, err := t.callTool(ev, tool, json.RawMessage(args), valid)
	if err != nil {
		return true, err
	}
	if err := t.DB.FinishToolCall(t.store, id, status, decision, result); err != nil {
		return true, err
	}
	if _, err := t.save(toolMessage(call.ID, modelText(result))); err != nil {
		return true, err
	}
	t.emit(ToolResult{Type: EventToolResult, ToolCallID: id, Status: status, Content: result})
	return t.ctx.Err() != nil, nil
}

// callTool decides by the permission, asks the user if needed, and calls the tool.
// result is MCP content in every case: what the model and the client get.
func (t *turn) callTool(ev ToolCallEvent, tool store.AgentTool, args json.RawMessage, valid bool) (status, decision string, result json.RawMessage, err error) {
	perm, err := t.DB.ToolPermission(t.store, tool.ID)
	if err != nil {
		return "", "", nil, err
	}
	decision = decisionAuto
	switch perm {
	case store.PermissionDeny:
		return store.ToolCallDenied, decision, textContent("The user does not allow this tool."), nil
	case store.PermissionAsk:
		d, err := t.askUser(ev)
		switch {
		case errors.Is(err, errApprovalTimeout):
			return store.ToolCallTimeout, "", textContent("The user did not answer in time; the tool was not called."), nil
		case err != nil:
			return store.ToolCallDenied, "", textContent("The tool was not called: the user left."), nil
		case d == Deny:
			return store.ToolCallDenied, string(d), textContent("The user denied this tool call."), nil
		case d == Always:
			if err := t.DB.SetToolPermissionByID(t.store, tool.ID, store.PermissionAllow); err != nil {
				return "", "", nil, err
			}
		}
		decision = string(d)
	}

	if !valid {
		return store.ToolCallError, decision, textContent("The tool was not called: its arguments are not valid JSON."), nil
	}
	if t.Tools == nil {
		return store.ToolCallError, decision, textContent("The tool was not called: the integrations service is not running."), nil
	}
	content, isError, err := t.Tools.CallTool(t.ctx, tool.Server, tool.Name, args)
	switch {
	case err != nil:
		return store.ToolCallError, decision, textContent("The tool call failed: " + err.Error()), nil
	case !json.Valid(content):
		content = textContent(string(content))
	}
	if isError {
		return store.ToolCallError, decision, content, nil
	}
	return store.ToolCallOK, decision, content, nil
}

func (t *turn) askUser(ev ToolCallEvent) (Decision, error) {
	ch := t.Approvals.register(ev.ToolCallID)
	ev.Type = EventApprovalRequired
	t.emit(ev)
	return t.Approvals.await(t.ctx, ev.ToolCallID, ch, cmp.Or(t.ApprovalTimeout, defaults.AgentApprovalTimeout))
}

// EventArguments is how clients see the arguments of a call, in events and in the
// history: the JSON the model wrote, or a JSON string when it is not valid JSON.
func EventArguments(args string) json.RawMessage {
	if json.Valid([]byte(args)) {
		return json.RawMessage(args)
	}
	quoted, _ := json.Marshal(args)
	return quoted
}
