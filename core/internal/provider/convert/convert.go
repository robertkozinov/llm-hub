// Package convert holds what the Anthropic and Gemini adapters share when they turn
// the OpenAI format into their own: data URLs, no-op values, reasoning details.
package convert

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// DataURL splits "data:<mime>;base64,<data>". ok is false for any other URL.
func DataURL(url string) (mime, data string, ok bool) {
	rest, ok := strings.CutPrefix(url, "data:")
	if !ok {
		return "", "", false
	}
	meta, data, ok := strings.Cut(rest, ",")
	if !ok {
		return "", "", false
	}
	mime, enc, _ := strings.Cut(meta, ";")
	if enc != "base64" {
		return "", "", false
	}
	return mime, data, true
}

// IsNoop tells a value that changes nothing: SDKs send n: 1, logprobs: false or
// presence_penalty: 0 by default, and that is not a request for the feature (ADR 12).
func IsNoop(raw json.RawMessage) bool {
	switch string(bytes.TrimSpace(raw)) {
	case "", "null", "false", "0", "0.0", `""`, "{}", "[]":
		return true
	}
	return false
}

// ReasoningDetail is one item of a message's reasoning_details, as OpenRouter names it:
// the provider's reasoning with what it needs back on the next turn (a signature).
type ReasoningDetail struct {
	Type      string `json:"type"` // ReasoningText or ReasoningEncrypted
	Text      string `json:"text,omitempty"`
	Signature string `json:"signature,omitempty"`
	Data      string `json:"data,omitempty"`
	Format    string `json:"format,omitempty"`
	Index     int    `json:"index"`
}

const (
	ReasoningText      = "reasoning.text"
	ReasoningEncrypted = "reasoning.encrypted"
)

// Reasoning reads reasoning_details of an assistant message sent back by the client.
func Reasoning(m llm.Message) []ReasoningDetail {
	raw, ok := m.Extra["reasoning_details"]
	if !ok {
		return nil
	}
	var out []ReasoningDetail
	json.Unmarshal(raw, &out) // a broken value from a client is ignored like an absent one
	return out
}

// SetReasoning puts the text and details on a message or a delta.
func SetReasoning(m *llm.Message, text string, details []ReasoningDetail) {
	if text == "" && len(details) == 0 {
		return
	}
	if m.Extra == nil {
		m.Extra = map[string]json.RawMessage{}
	}
	if text != "" {
		m.Extra["reasoning"], _ = json.Marshal(text)
	}
	if len(details) > 0 {
		m.Extra["reasoning_details"], _ = json.Marshal(details)
	}
}

// Text joins the text of a content: a string or the text parts.
func Text(c llm.Content) string {
	if c.Text != nil {
		return *c.Text
	}
	var b strings.Builder
	for _, p := range c.Parts {
		if p.Type == "text" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}

// Raw marshals v; for values built by the adapter, which always encode.
func Raw(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("convert.Raw: %v", err))
	}
	return b
}

// BadRequest is a 400 for a request the adapter cannot translate.
func BadRequest(code, param, msg string) *llm.APIError {
	return &llm.APIError{HTTPStatus: http.StatusBadRequest, Message: msg, Type: "invalid_request_error", Code: code, Param: param}
}

// Stop reads "stop": a string or an array of strings.
func Stop(raw json.RawMessage) ([]string, error) {
	if IsNoop(raw) {
		return nil, nil
	}
	var one string
	if json.Unmarshal(raw, &one) == nil {
		return []string{one}, nil
	}
	var many []string
	if err := json.Unmarshal(raw, &many); err != nil {
		return nil, BadRequest("invalid_value", "stop", "stop must be a string or an array of strings")
	}
	return many, nil
}

// ToolChoice is "tool_choice" in the OpenAI form.
type ToolChoice struct {
	Mode     string // "auto", "none", "required", "function"; empty: not sent
	Function string // for "function"
	Raw      json.RawMessage
}

func ParseToolChoice(raw json.RawMessage) ToolChoice {
	tc := ToolChoice{Raw: raw}
	if IsNoop(raw) {
		return ToolChoice{}
	}
	var mode string
	if json.Unmarshal(raw, &mode) == nil {
		tc.Mode = mode
		return tc
	}
	var obj struct {
		Type     string `json:"type"`
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	}
	if json.Unmarshal(raw, &obj) == nil && obj.Type == "function" {
		tc.Mode, tc.Function = "function", obj.Function.Name
	}
	return tc // Mode empty for a provider's own form: passed as is
}

// ResponseFormat is "response_format" in the OpenAI form.
type ResponseFormat struct {
	Type   string // "text", "json_object", "json_schema"
	Schema json.RawMessage
}

func ParseResponseFormat(raw json.RawMessage) ResponseFormat {
	var rf struct {
		Type       string `json:"type"`
		JSONSchema struct {
			Schema json.RawMessage `json:"schema"`
		} `json:"json_schema"`
	}
	if IsNoop(raw) || json.Unmarshal(raw, &rf) != nil {
		return ResponseFormat{}
	}
	return ResponseFormat{Type: rf.Type, Schema: rf.JSONSchema.Schema}
}

// Usage builds the OpenAI usage: prompt tokens include cached ones, as OpenAI counts them.
func Usage(prompt, completion, cached, cacheWrite, reasoning int) *llm.Usage {
	u := &llm.Usage{PromptTokens: prompt, CompletionTokens: completion, TotalTokens: prompt + completion}
	details := map[string]int{"cached_tokens": cached}
	if cacheWrite > 0 {
		details["cache_write_tokens"] = cacheWrite
	}
	u.Extra = map[string]json.RawMessage{"prompt_tokens_details": Raw(details)}
	if reasoning > 0 {
		u.Extra["completion_tokens_details"] = Raw(map[string]int{"reasoning_tokens": reasoning})
	}
	return u
}

func Ptr[T any](v T) *T { return &v }
