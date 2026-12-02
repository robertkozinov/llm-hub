// Package openai is the adapter for OpenAI-compatible providers
// (OpenAI, Groq, DeepSeek, Ollama, ...).
package openai

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

const (
	maxErrorBody = 64 << 10 // read at most this much of an error response
	maxErrorText = 300      // keep at most this much of a non-JSON error body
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
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	resp, err := a.do(ctx, cancel, c, method, path, payload)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	body := watchIdle(resp.Body, c, cancel)
	defer body.Stop()
	if err := decodeBody(body, cmp.Or(a.MaxResponseBytes, defaults.MaxResponseBytes), out); err != nil {
		return fmt.Errorf("%s: %w", c.Code, err) // after an idle cut, net/http reports the cancel cause
	}
	return nil
}

// do sends the request and returns the response only for a 2xx status;
// any other status becomes a *provider.UpstreamError. cancel must cancel ctx:
// it cuts the request when the headers are late.
func (a *Adapter) do(ctx context.Context, cancel context.CancelCauseFunc, c provider.Conn, method, path string, payload any) (*http.Response, error) {
	var body io.Reader
	if payload != nil {
		b, err := json.Marshal(payload)
		if err != nil {
			return nil, fmt.Errorf("%s: encode request: %w", c.Code, err)
		}
		body = bytes.NewReader(b)
	}

	httpReq, err := http.NewRequestWithContext(ctx, method, c.BaseURL+path, body)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Code, err)
	}
	if payload != nil {
		httpReq.Header.Set("Content-Type", "application/json")
	}
	if c.APIKey != "" {
		httpReq.Header.Set("Authorization", "Bearer "+c.APIKey)
	}

	timer := startFirstByteTimer(c, cancel)
	resp, err := a.client.Do(httpReq)
	timer.Stop()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", c.Code, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		defer resp.Body.Close()
		return nil, readUpstreamError(c.Code, resp)
	}
	return resp, nil
}

func decodeBody(r io.Reader, limit int64, v any) error {
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil {
		return err
	}
	if int64(len(data)) > limit {
		return fmt.Errorf("response is larger than %d bytes", limit)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	return nil
}

// readUpstreamError understands the OpenAI error shape, Ollama's {"error":"text"},
// numeric codes, and falls back to the start of the body for non-JSON responses.
func readUpstreamError(providerCode string, resp *http.Response) *provider.UpstreamError {
	data, _ := io.ReadAll(io.LimitReader(resp.Body, maxErrorBody))
	e := &provider.UpstreamError{
		Provider:   providerCode,
		Status:     resp.StatusCode,
		RetryAfter: resp.Header.Get("Retry-After"),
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
		e.Message = cutText(strings.TrimSpace(string(data)), maxErrorText)
	}
	if e.Message == "" {
		e.Message = http.StatusText(resp.StatusCode)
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

func cutText(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return strings.ToValidUTF8(s[:n], "")
}
