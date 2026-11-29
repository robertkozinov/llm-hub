package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

// Images arrive as base64 inside the JSON. A var so tests can lower it.
var maxBodyBytes int64 = 32 << 20

// Silence longer than this makes the gateway send ": keep-alive" to the client. A var so tests can lower it.
var keepAliveInterval = 15 * time.Second

func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	req, apiErr := readChatRequest(w, r)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}

	target, apiErr := s.Router.Resolve(req.Model)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	ri := infoFrom(r.Context())
	ri.provider, ri.model = target.Provider.Code, target.Model

	conn, err := s.conn(target.Provider)
	if err != nil {
		s.Logger.Error("provider key", "provider", target.Provider.Code, "error", err)
		writeError(w, internalError())
		return
	}
	req.Model = target.Model

	if req.Stream {
		s.chatStream(w, r, conn, req)
		return
	}
	resp, err := s.Adapter.Chat(r.Context(), conn, req)
	if err != nil {
		s.providerFailed(w, r, conn.Code, err)
		return
	}
	resp.Model = prefixModel(conn.Code, resp.Model, req.Model)
	writeJSON(w, http.StatusOK, resp)
}

// chatStream answers with SSE. Errors before the first byte are plain JSON with a status;
// after that the status is already sent, so an error becomes the last event, without [DONE].
func (s *server) chatStream(w http.ResponseWriter, r *http.Request, conn provider.Conn, req *llm.ChatRequest) {
	// The adapter always asks the provider for usage; the client gets it only if it asked too.
	wantUsage := req.StreamOptions != nil && req.StreamOptions.IncludeUsage

	stream, err := s.Adapter.ChatStream(r.Context(), conn, req)
	if err != nil {
		s.providerFailed(w, r, conn.Code, err)
		return
	}
	defer stream.Close() // also cancels the provider request if the client left

	sw, err := sse.NewWriter(w, keepAliveInterval)
	if err != nil {
		s.Logger.Error("stream", "error", err)
		writeError(w, internalError())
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
			if r.Context().Err() != nil {
				return
			}
			s.Logger.Warn("provider stream error", "provider", conn.Code, "error", err)
			sw.Data(llm.ErrorBody{Error: provider.MapError(err)})
			return
		}
		if !wantUsage {
			if len(chunk.Choices) == 0 && chunk.Usage != nil {
				continue
			}
			chunk.Usage = nil
		}
		chunk.Model = prefixModel(conn.Code, chunk.Model, req.Model)
		if err := sw.Data(chunk); err != nil {
			return // the client is gone
		}
	}
}

func (s *server) providerFailed(w http.ResponseWriter, r *http.Request, code string, err error) {
	if r.Context().Err() != nil {
		return // the client is gone, nobody to answer
	}
	s.Logger.Warn("provider error", "provider", code, "error", err)
	writeError(w, provider.MapError(err))
}

func readChatRequest(w http.ResponseWriter, r *http.Request) (*llm.ChatRequest, *llm.APIError) {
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
