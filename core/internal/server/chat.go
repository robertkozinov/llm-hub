package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/metered"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// Codes of requests that ended without the provider's answer.
const (
	codeClientClosed = "client_closed"
	codeShuttingDown = "gateway_shutting_down"
)

var errShuttingDown = errors.New("gateway is shutting down")

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	defer s.begin()()
	ri := infoFrom(r.Context())
	ri.chat = true

	// StopRequests cancels this context with errShuttingDown, which tells a request
	// stopped by the gateway from one whose client left.
	ctx, cancel := context.WithCancelCause(r.Context())
	defer cancel(nil)
	defer context.AfterFunc(s.stopCtx, func() { cancel(errShuttingDown) })()
	r = r.WithContext(ctx)

	req, apiErr := readChatRequest(w, r, s.MaxBodyBytes)
	if apiErr != nil {
		fail(w, ri, apiErr)
		return
	}
	ri.stream = req.Stream

	target, apiErr := stateFrom(ctx).router.Resolve(req.Model)
	if apiErr != nil {
		fail(w, ri, apiErr)
		return
	}
	conn := target.Conn
	ri.provider, ri.model = conn.Code, target.Model
	req.Model = target.Model
	if info, ok := s.catalog.Load().Lookup(conn.Code, target.Model); ok && info.Output != nil {
		conn.ModelMaxOutput = int(*info.Output)
	}

	if req.Stream {
		s.chatStream(w, r, conn, req)
		return
	}
	resp, err := s.Adapter.Chat(ctx, conn, req)
	if err != nil {
		s.providerFailed(w, r, conn.Code, err)
		return
	}
	ri.usage = resp.Usage
	resp.Model = prefixModel(conn.Code, resp.Model, req.Model)
	writeJSON(w, http.StatusOK, resp)
}

// chatStream answers with SSE. Errors before the first byte are plain JSON with a status;
// after that the status is already sent, so an error becomes the last event, without [DONE].
func (s *Server) chatStream(w http.ResponseWriter, r *http.Request, conn provider.Conn, req *llm.ChatRequest) {
	ri := infoFrom(r.Context())
	start := time.Now()
	// The adapter always asks the provider for usage; the client gets it only if it asked too.
	wantUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage

	upstream, err := s.Adapter.ChatStream(r.Context(), conn, req)
	if err != nil {
		s.providerFailed(w, r, conn.Code, err)
		return
	}
	stream := metered.New(upstream, req)
	defer stream.Close() // also cancels the provider request if the client left
	defer func() { ri.usage, ri.estimated = stream.Usage() }()

	sw, err := sse.NewWriter(w, s.KeepAliveInterval)
	if err != nil {
		s.Logger.Error("stream", "error", err)
		fail(w, ri, internalError())
		return
	}
	defer sw.Close()

	for {
		chunk, err := stream.Recv()
		if err == io.EOF {
			sw.Done()
			return
		}
		if err != nil {
			switch code := stopCode(r.Context()); code {
			case codeShuttingDown:
				ri.errCode = code
				sw.Data(llm.ErrorBody{Error: shuttingDown()})
			case codeClientClosed:
				ri.errCode = code
			default:
				s.logProviderError("provider stream error", conn.Code, err)
				e := provider.MapError(err)
				ri.errCode = errorCode(e)
				sw.Data(llm.ErrorBody{Error: e})
			}
			return
		}
		if ri.firstToken == 0 {
			ri.firstToken = max(time.Since(start), time.Millisecond) // zero means "no chunk yet"
		}
		if !wantUsage {
			if len(chunk.Choices) == 0 && chunk.Usage != nil {
				continue
			}
			chunk.Usage = nil
		}
		chunk.Model = prefixModel(conn.Code, chunk.Model, req.Model)
		if err := sw.Data(chunk); err != nil {
			ri.errCode = codeClientClosed
			return
		}
	}
}

func (s *Server) providerFailed(w http.ResponseWriter, r *http.Request, code string, err error) {
	ri := infoFrom(r.Context())
	switch stopCode(r.Context()) {
	case codeClientClosed:
		ri.errCode = codeClientClosed // nobody to answer
		return
	case codeShuttingDown:
		fail(w, ri, shuttingDown())
		return
	}
	s.logProviderError("provider error", code, err)
	fail(w, ri, provider.MapError(err))
}

// fail answers with the error and notes its code for the request log.
func fail(w http.ResponseWriter, ri *requestInfo, e *llm.APIError) {
	ri.errCode = errorCode(e)
	writeError(w, e)
}

// errorCode is the code of the error, or its type if the provider gave no code:
// the request log must tell a failed request from a successful one.
func errorCode(e *llm.APIError) string {
	return cmp.Or(e.Code, e.Type, "error")
}

// stopCode says why the request context ended, or "" if it has not.
func stopCode(ctx context.Context) string {
	switch {
	case ctx.Err() == nil:
		return ""
	case errors.Is(context.Cause(ctx), errShuttingDown):
		return codeShuttingDown
	default:
		return codeClientClosed
	}
}

func shuttingDown() *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusServiceUnavailable,
		Message:    "gateway is shutting down",
		Type:       "api_error",
		Code:       codeShuttingDown,
	}
}

// logEntry is the request log entry of a finished chat request. It holds counts and
// times only, never the text (ADR 6).
func logEntry(start time.Time, status int, ri *requestInfo) store.LogEntry {
	e := store.LogEntry{
		CreatedAt: start,
		Provider:  ri.provider,
		Model:     ri.model,
		Client:    ri.client,
		Token:     ri.token,
		Stream:    ri.stream,
		Status:    status,
		ErrorCode: ri.errCode,
		LatencyMS: time.Since(start).Milliseconds(),
	}
	if ri.firstToken > 0 {
		ms := ri.firstToken.Milliseconds()
		e.FirstTokenMS = &ms
	}
	setUsage(&e, ri.usage, ri.estimated)
	return e
}

func setUsage(e *store.LogEntry, u *llm.Usage, estimated bool) {
	if u == nil {
		return
	}
	prompt, completion := int64(u.PromptTokens), int64(u.CompletionTokens)
	e.PromptTokens, e.CompletionTokens = &prompt, &completion
	e.CachedTokens = cachedTokens(u)
	e.UsageEstimated = estimated
}

// cachedTokens reads usage.prompt_tokens_details.cached_tokens, which OpenAI and our
// Anthropic and Gemini adapters report.
func cachedTokens(u *llm.Usage) int64 {
	var d struct {
		CachedTokens int64 `json:"cached_tokens"`
	}
	if raw, ok := u.Extra["prompt_tokens_details"]; ok {
		json.Unmarshal(raw, &d)
	}
	return d.CachedTokens
}

func readChatRequest(w http.ResponseWriter, r *http.Request, maxBodyBytes int64) (*llm.ChatRequest, *llm.APIError) {
	data, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooBig *http.MaxBytesError
	if errors.As(err, &tooBig) {
		return nil, &llm.APIError{
			HTTPStatus: http.StatusRequestEntityTooLarge,
			Message:    fmt.Sprintf("request body is larger than %d MB", maxBodyBytes>>20),
			Type:       "invalid_request_error",
			Code:       "request_too_large",
		}
	}
	if err != nil {
		return nil, &llm.APIError{HTTPStatus: http.StatusBadRequest, Message: "could not read request body", Type: "invalid_request_error"}
	}

	var req llm.ChatRequest
	if err := json.Unmarshal(data, &req); err != nil {
		return nil, &llm.APIError{
			HTTPStatus: http.StatusBadRequest,
			Message:    fmt.Sprintf("invalid JSON body: %v", err),
			Type:       "invalid_request_error",
			Code:       "invalid_json",
		}
	}
	return &req, nil
}

// prefixModel makes the response name the model the way the client addresses it,
// as OpenRouter does: "openai/gpt-4o-2024-08-06".
func prefixModel(code, fromProvider, requested string) string {
	if fromProvider == "" {
		fromProvider = requested
	}
	return code + "/" + fromProvider
}
