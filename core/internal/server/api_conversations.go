package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/agent"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const (
	defaultConversationLimit = 50
	maxConversationLimit     = 200
)

type conversationView struct {
	ID        int64     `json:"id"`
	Title     *string   `json:"title"`
	Model     string    `json:"model"`
	SkillID   *int64    `json:"skill_id"`
	Source    string    `json:"source"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

func newConversationView(c store.Conversation) conversationView {
	v := conversationView{ID: c.ID, Model: c.Model, SkillID: c.SkillID, Source: c.Source,
		CreatedAt: c.CreatedAt.UTC(), UpdatedAt: c.UpdatedAt.UTC()}
	if c.Title != "" {
		v.Title = &c.Title
	}
	return v
}

type messageView struct {
	ID        int64           `json:"id"`
	Role      string          `json:"role"`
	Message   json.RawMessage `json:"message"` // the whole message in the OpenAI format
	CreatedAt time.Time       `json:"created_at"`
	// MCPCalls is on assistant messages only: the calls the message made, empty for none.
	MCPCalls []mcpCallView `json:"mcp_calls,omitzero"`
}

// mcpCallView: id is the number the stream events call tool_call_id; tool_call_id is
// the model's id of the call, as in message.tool_calls.
type mcpCallView struct {
	ID         int64           `json:"id"`
	ToolCallID *string         `json:"tool_call_id"`
	Server     string          `json:"server"`
	Tool       string          `json:"tool"`
	Arguments  json.RawMessage `json:"arguments"`
	Status     string          `json:"status"`
	Decision   *string         `json:"decision"`
	Result     json.RawMessage `json:"result"` // MCP content; null while pending
	CreatedAt  time.Time       `json:"created_at"`
}

func newMCPCallView(c store.ToolCall) mcpCallView {
	v := mcpCallView{ID: c.ID, Server: c.Server, Tool: c.Tool, Status: c.Status,
		Arguments: agent.EventArguments(c.Arguments), Result: c.Result, CreatedAt: c.CreatedAt.UTC()}
	if c.CallID != "" {
		v.ToolCallID = &c.CallID
	}
	if c.Decision != "" {
		v.Decision = &c.Decision
	}
	if v.Result == nil {
		v.Result = json.RawMessage("null")
	}
	return v
}

// listConversations: GET /api/conversations?limit=50&before=<id>, most recently updated
// first. For the next page, pass the id of the last conversation of this one as before.
func (s *Server) listConversations(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	limit, apiErr := parseInt(q.Get("limit"), "limit", defaultConversationLimit, 1, maxConversationLimit)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	before, apiErr := parseInt(q.Get("before"), "before", 0, 1, -1)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	list, err := s.DB.Conversations(r.Context(), limit, int64(before))
	if err != nil {
		s.internalError(w, "list conversations", err)
		return
	}
	data := make([]conversationView, len(list))
	for i, c := range list {
		data[i] = newConversationView(c)
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) addConversation(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Model   string `json:"model"`
		SkillID *int64 `json:"skill_id"`
		Title   string `json:"title"`
		Source  string `json:"source"` // llmhub chat sends "cli"
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if apiErr := checkModel(req.Model); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	switch req.Source {
	case "":
		req.Source = store.SourceGUI
	case store.SourceGUI, store.SourceCLI:
	default:
		writeError(w, invalidParam("source", "%s", fmt.Sprintf("source %q: use gui or cli", req.Source)))
		return
	}
	c, err := s.DB.AddConversation(r.Context(), store.Conversation{
		Model: req.Model, SkillID: req.SkillID, Title: req.Title, Source: req.Source})
	if err != nil {
		s.storeError(w, "add conversation", err)
		return
	}
	writeJSON(w, http.StatusCreated, newConversationView(c))
}

func (s *Server) getConversation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "conversation")
	if !ok {
		return
	}
	c, err := s.DB.Conversation(r.Context(), id)
	if err != nil {
		s.storeError(w, "read conversation", err)
		return
	}
	msgs, err := s.DB.Messages(r.Context(), id)
	if err != nil {
		s.internalError(w, "read messages", err)
		return
	}
	calls, err := s.DB.ConversationToolCalls(r.Context(), id)
	if err != nil {
		s.internalError(w, "read tool calls", err)
		return
	}
	byMessage := map[int64][]mcpCallView{}
	for _, c := range calls {
		byMessage[c.MessageID] = append(byMessage[c.MessageID], newMCPCallView(c))
	}
	views := make([]messageView, len(msgs))
	for i, m := range msgs {
		views[i] = messageView{ID: m.ID, Role: m.Role, Message: m.Message, CreatedAt: m.CreatedAt.UTC()}
		if m.Role == "assistant" {
			// Not nil: omitzero keeps an empty list on an assistant message.
			views[i].MCPCalls = append([]mcpCallView{}, byMessage[m.ID]...)
		}
	}
	writeJSON(w, http.StatusOK, struct {
		conversationView
		Messages []messageView `json:"messages"`
	}{newConversationView(c), views})
}

func (s *Server) updateConversation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "conversation")
	if !ok {
		return
	}
	var req struct {
		Title   *string         `json:"title"`
		Model   *string         `json:"model"`
		SkillID json.RawMessage `json:"skill_id"` // null removes the skill
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	p := store.ConversationPatch{Title: req.Title, Model: req.Model}
	if req.Model != nil {
		if apiErr := checkModel(*req.Model); apiErr != nil {
			writeError(w, apiErr)
			return
		}
	}
	if req.SkillID != nil {
		if bytes.Equal(req.SkillID, []byte("null")) {
			p.ClearSkill = true
		} else if err := json.Unmarshal(req.SkillID, &p.SkillID); err != nil {
			writeError(w, invalidParam("skill_id", "skill_id must be a skill id or null"))
			return
		}
	}
	c, err := s.DB.UpdateConversation(r.Context(), id, p)
	if err != nil {
		s.storeError(w, "update conversation", err)
		return
	}
	writeJSON(w, http.StatusOK, newConversationView(c))
}

func (s *Server) deleteConversation(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "conversation")
	if !ok {
		return
	}
	if err := s.DB.DeleteConversation(r.Context(), id); err != nil {
		s.storeError(w, "delete conversation", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// checkModel checks only the form: the provider is checked by the store and the
// model itself by the provider, when the conversation first asks it.
func checkModel(model string) *llm.APIError {
	code, name, ok := strings.Cut(model, "/")
	if !ok || code == "" || name == "" {
		return badRequest("invalid_model", fmt.Sprintf("invalid model %q: use the form <provider>/<model>", model))
	}
	return nil
}

// pathID reads {id}; an id that is not a number names nothing, so it is a 404.
func pathID(w http.ResponseWriter, r *http.Request, what string) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		writeError(w, notFoundError(what+"_not_found", "%s", fmt.Sprintf("no %s with id %q", strings.ReplaceAll(what, "_", " "), r.PathValue("id"))))
		return 0, false
	}
	return id, true
}

// storeError answers the store's errors of chats and skills with their API codes.
func (s *Server) storeError(w http.ResponseWriter, op string, err error) {
	switch {
	case errors.Is(err, store.ErrConversationNotFound):
		writeError(w, notFoundError("conversation_not_found", "%s", err.Error()))
	case errors.Is(err, store.ErrSkillNotFound):
		writeError(w, notFoundError("skill_not_found", "%s", err.Error()))
	case errors.Is(err, store.ErrToolCallNotFound):
		writeError(w, notFoundError("tool_call_not_found", "%s", err.Error()))
	case errors.Is(err, store.ErrUnknownProvider):
		writeError(w, notFoundError("model_not_found", "%s", err.Error()))
	case errors.Is(err, store.ErrSkillNameTaken):
		writeError(w, &llm.APIError{HTTPStatus: http.StatusConflict, Message: err.Error(),
			Type: "invalid_request_error", Code: "skill_name_taken"})
	default:
		s.internalError(w, op, err)
	}
}
