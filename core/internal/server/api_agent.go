package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/agent"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// postMessage: POST /api/conversations/{id}/messages {content} runs one turn of the
// agent loop and streams its events (ADR 13). Errors before the stream starts are plain
// JSON with a status; after that they are error events, and done always ends the stream.
func (s *Server) postMessage(w http.ResponseWriter, r *http.Request) {
	defer s.begin()()
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer context.AfterFunc(s.stopCtx, func() { cancel(errShuttingDown) })()

	id, ok := pathID(w, r, "conversation")
	if !ok {
		return
	}
	var req struct {
		Content llm.Content `json:"content"` // a string or OpenAI content parts
	}
	if apiErr := readJSONLimit(w, r, &req, s.MaxBodyBytes); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if req.Content.IsZero() || req.Content.Null || (req.Content.Text != nil && *req.Content.Text == "") || (req.Content.Parts != nil && len(req.Content.Parts) == 0) {
		writeError(w, invalidParam("content", "content must be a non-empty string or array of content parts"))
		return
	}
	conv, err := s.DB.Conversation(ctx, id)
	if err != nil {
		s.storeError(w, "read conversation", err)
		return
	}
	ri := infoFrom(ctx)
	ri.provider, ri.model, _ = strings.Cut(conv.Model, "/")
	if !s.agent.Lock(id) {
		writeError(w, &llm.APIError{HTTPStatus: http.StatusConflict, Type: "invalid_request_error", Code: "conversation_busy",
			Message: "the conversation is still answering the previous message"})
		return
	}
	defer s.agent.Unlock(id)

	sw, err := sse.NewWriter(w, s.KeepAliveInterval)
	if err != nil {
		s.internalError(w, "stream", err)
		return
	}
	defer sw.Close()
	s.agent.Run(ctx, conv, req.Content, func(ev any) error { return sw.Data(ev) })
	if stopCode(ctx) == codeShuttingDown {
		sw.Data(agent.ErrorEvent{Type: agent.EventError, Error: shuttingDown()})
	}
	sw.Data(agent.Done{Type: agent.EventDone})
}

// decideToolCall: POST /api/tool-calls/{id}/decision {decision: once|always|deny}.
func (s *Server) decideToolCall(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(w, r, "tool_call")
	if !ok {
		return
	}
	var req struct {
		Decision agent.Decision `json:"decision"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	switch req.Decision {
	case agent.Once, agent.Always, agent.Deny:
	default:
		writeError(w, invalidParam("decision", "%s", fmt.Sprintf("decision %q: use once, always or deny", req.Decision)))
		return
	}
	if s.approvals.Decide(id, req.Decision) {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if _, err := s.DB.ToolCallStatus(r.Context(), id); err != nil {
		s.storeError(w, "read tool call", err)
		return
	}
	writeError(w, &llm.APIError{HTTPStatus: http.StatusConflict, Type: "invalid_request_error", Code: "tool_call_not_pending",
		Message: fmt.Sprintf("tool call %d is not waiting for a decision", id)})
}

// agentModel sends the agent loop's requests through the same router and adapters as
// /v1 and writes each to the request log with its conversation (decision 13).
type agentModel struct{ s *Server }

func (m agentModel) ChatStream(ctx context.Context, conversationID int64, req *llm.ChatRequest) (provider.Stream, error) {
	s := m.s
	ls := &loggedStream{s: s, ctx: ctx, start: time.Now(), entry: store.LogEntry{
		Client: serviceClient, Stream: true, ConversationID: conversationID, Status: http.StatusOK}}
	target, apiErr := s.state.Load().router.Resolve(req.Model)
	if apiErr != nil {
		return nil, ls.failed(apiErr)
	}
	conn := target.Conn
	ls.entry.Provider, ls.entry.Model = conn.Code, target.Model
	req.Model = target.Model
	if info, ok := s.catalog.Load().Lookup(conn.Code, target.Model); ok && info.Output != nil {
		conn.ModelMaxOutput = int(*info.Output)
	}
	stream, err := s.Adapter.ChatStream(ctx, conn, req)
	if err != nil {
		if ctx.Err() == nil {
			s.logProviderError("provider error", conn.Code, err)
		}
		return nil, ls.failed(provider.MapError(err))
	}
	ls.stream = stream
	return ls, nil
}

// loggedStream writes the request log entry when it is closed.
type loggedStream struct {
	s      *Server
	ctx    context.Context
	stream provider.Stream
	start  time.Time
	entry  store.LogEntry
	closed bool
}

// failed logs a request that got no stream and returns its error.
func (ls *loggedStream) failed(e *llm.APIError) error {
	ls.entry.Status = e.HTTPStatus
	ls.entry.ErrorCode = errorCode(e)
	if code := stopCode(ls.ctx); code != "" {
		ls.entry.Status, ls.entry.ErrorCode = 499, code
	}
	ls.write()
	return e
}

func (ls *loggedStream) Recv() (*llm.ChatResponse, error) {
	chunk, err := ls.stream.Recv()
	switch {
	case err == io.EOF:
		return nil, err
	case err != nil:
		if code := stopCode(ls.ctx); code != "" {
			ls.entry.ErrorCode = code
			return nil, err
		}
		ls.s.logProviderError("provider stream error", ls.entry.Provider, err)
		e := provider.MapError(err)
		ls.entry.ErrorCode = errorCode(e)
		return nil, e
	}
	if ls.entry.FirstTokenMS == nil {
		ms := max(time.Since(ls.start), time.Millisecond).Milliseconds()
		ls.entry.FirstTokenMS = &ms
	}
	if u := chunk.Usage; u != nil {
		prompt, completion := int64(u.PromptTokens), int64(u.CompletionTokens)
		ls.entry.PromptTokens, ls.entry.CompletionTokens = &prompt, &completion
		ls.entry.CachedTokens = cachedTokens(u)
	}
	return chunk, nil
}

func (ls *loggedStream) Close() error {
	if ls.closed {
		return nil
	}
	ls.closed = true
	err := ls.stream.Close()
	if ls.entry.ErrorCode == "" && ls.ctx.Err() != nil {
		ls.entry.ErrorCode = stopCode(ls.ctx)
	}
	ls.write()
	return err
}

func (ls *loggedStream) write() {
	ls.entry.CreatedAt = ls.start
	ls.entry.LatencyMS = time.Since(ls.start).Milliseconds()
	ls.s.log.Add(ls.entry)
}

// readJSONLimit reads a request of our own clients; postMessage gives a larger limit
// for images.
func readJSONLimit(w http.ResponseWriter, r *http.Request, v any, limit int64) *llm.APIError {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit))
	dec.DisallowUnknownFields() // our own clients: a typo in a field name should fail loudly
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return &llm.APIError{HTTPStatus: http.StatusRequestEntityTooLarge, Message: "request body is too large",
				Type: "invalid_request_error", Code: "request_too_large"}
		}
		return badRequest("invalid_json", fmt.Sprintf("invalid JSON body: %v", err))
	}
	return nil
}
