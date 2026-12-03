// Package openai is the adapter for OpenAI-compatible providers
// (OpenAI, Groq, DeepSeek, Ollama, ...).
package openai

import (
	"context"
	"encoding/json"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/httpx"
)

var _ provider.Adapter = (*Adapter)(nil)

type Adapter struct {
	client *http.Client
	// A broken or hostile provider must not exhaust gateway memory. Zero means defaults.MaxResponseBytes.
	MaxResponseBytes int64
}

func New(client *http.Client) *Adapter {
	return &Adapter{client: client}
}

func (a *Adapter) Chat(ctx context.Context, c provider.Conn, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	body := *req // only top-level fields are changed, so a shallow copy keeps the caller's request intact
	body.Stream = false

	var out llm.ChatResponse
	if err := a.fetch(ctx, c, http.MethodPost, "/chat/completions", body, &out); err != nil {
		return nil, err
	}
	return &out, nil
}

func (a *Adapter) ListModels(ctx context.Context, c provider.Conn) ([]llm.Model, error) {
	var list llm.ModelList
	if err := a.fetch(ctx, c, http.MethodGet, "/models", nil, &list); err != nil {
		return nil, err
	}
	return list.Data, nil
}

// fetch sends a plain (non-stream) request and decodes the JSON response into out.
func (a *Adapter) fetch(ctx context.Context, c provider.Conn, method, path string, payload, out any) error {
	return httpx.Fetch(ctx, a.client, c, request(c, method, path, payload), readUpstreamError(c.Code), a.MaxResponseBytes, out)
}

func request(c provider.Conn, method, path string, payload any) httpx.Request {
	h := http.Header{}
	if c.APIKey != "" {
		h.Set("Authorization", "Bearer "+c.APIKey)
	}
	return httpx.Request{Method: method, URL: c.BaseURL + path, Header: h, Payload: payload}
}

// readUpstreamError understands the OpenAI error shape, Ollama's {"error":"text"},
// numeric codes, and falls back to the start of the body for non-JSON responses.
func readUpstreamError(providerCode string) httpx.ReadError {
	return func(status int, header http.Header, data []byte) error {
		return parseUpstreamError(providerCode, status, header, data)
	}
}

func parseUpstreamError(providerCode string, status int, header http.Header, data []byte) *provider.UpstreamError {
	e := &provider.UpstreamError{
		Provider:   providerCode,
		Status:     status,
		RetryAfter: header.Get("Retry-After"),
	}

	var envelope struct {
		Error   json.RawMessage `json:"error"`
		Message string          `json:"message"`
	}
	if json.Unmarshal(data, &envelope) == nil {
		fillFromError(e, envelope.Error)
		if e.Message == "" {
			e.Message = envelope.Message
		}
	}

	if e.Message == "" {
		e.Message = httpx.FallbackMessage(status, data)
	}
	return e
}

// fillFromError reads the value of an "error" key: an OpenAI-style object or a plain string.
func fillFromError(e *provider.UpstreamError, raw json.RawMessage) {
	var obj struct {
		Message string          `json:"message"`
		Type    string          `json:"type"`
		Code    json.RawMessage `json:"code"`
	}
	var text string
	switch {
	case json.Unmarshal(raw, &obj) == nil:
		e.Message, e.Type, e.Code = obj.Message, obj.Type, rawCode(obj.Code)
	case json.Unmarshal(raw, &text) == nil:
		e.Message = text
	}
}

// rawCode turns a JSON code ("invalid_api_key", 400 or null) into a string.
func rawCode(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	if len(raw) == 0 || string(raw) == "null" {
		return ""
	}
	return string(raw)
}
