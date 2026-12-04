// Package llm holds the gateway's internal chat format. It mirrors OpenAI Chat
// Completions; fields the gateway does not know are kept in Extra and written back.
package llm

import (
	"bytes"
	"encoding/json"
	"fmt"
)

type ChatRequest struct {
	Model               string                     `json:"model"`
	Messages            []Message                  `json:"messages"`
	Stream              bool                       `json:"stream,omitempty"`
	StreamOptions       *StreamOptions             `json:"stream_options,omitempty"`
	Tools               []Tool                     `json:"tools,omitempty"`
	ToolChoice          json.RawMessage            `json:"tool_choice,omitempty"`
	Temperature         *float64                   `json:"temperature,omitempty"`
	TopP                *float64                   `json:"top_p,omitempty"`
	MaxTokens           *int                       `json:"max_tokens,omitempty"`
	MaxCompletionTokens *int                       `json:"max_completion_tokens,omitempty"`
	Stop                json.RawMessage            `json:"stop,omitempty"`
	Seed                *int64                     `json:"seed,omitempty"`
	N                   *int                       `json:"n,omitempty"` // number of choices to generate; passed as is, some providers accept only 1
	ResponseFormat      json.RawMessage            `json:"response_format,omitempty"`
	Extra               map[string]json.RawMessage `json:"-"`
}

type StreamOptions struct {
	IncludeUsage bool                       `json:"include_usage"` // false and absent mean the same
	Extra        map[string]json.RawMessage `json:"-"`             // e.g. include_obfuscation
}

// Message is used both for full messages and for stream deltas.
type Message struct {
	Role       string                     `json:"role,omitempty"`
	Content    Content                    `json:"content,omitzero"`
	Name       string                     `json:"name,omitempty"`
	ToolCalls  []ToolCall                 `json:"tool_calls,omitempty"`
	ToolCallID string                     `json:"tool_call_id,omitempty"`
	Extra      map[string]json.RawMessage `json:"-"` // reasoning_content, refusal, etc.
}

// Content is a JSON string, an array of parts, or null.
// The zero value means the key was absent, which is not the same as null:
// a stream delta without content must not get "content": null.
type Content struct {
	Text  *string
	Parts []ContentPart
	Null  bool
}

func (c Content) IsZero() bool {
	return c.Text == nil && c.Parts == nil && !c.Null
}

type ContentPart struct {
	Type     string                     `json:"type"`
	Text     string                     `json:"text,omitempty"`
	ImageURL *ImageURL                  `json:"image_url,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

type ImageURL struct {
	URL    string                     `json:"url"`
	Detail string                     `json:"detail,omitempty"`
	Extra  map[string]json.RawMessage `json:"-"`
}

type Tool struct {
	Type     string                     `json:"type"`
	Function FunctionDef                `json:"function"`
	Extra    map[string]json.RawMessage `json:"-"`
}

type FunctionDef struct {
	Name        string                     `json:"name"`
	Description string                     `json:"description,omitempty"`
	Parameters  json.RawMessage            `json:"parameters,omitempty"`
	Strict      *bool                      `json:"strict,omitempty"`
	Extra       map[string]json.RawMessage `json:"-"`
}

type ToolCall struct {
	Index    *int                       `json:"index,omitempty"` // stream only; a pointer so that 0 is kept
	ID       string                     `json:"id,omitempty"`
	Type     string                     `json:"type,omitempty"`
	Function *FunctionCall              `json:"function,omitempty"`
	Extra    map[string]json.RawMessage `json:"-"`
}

type FunctionCall struct {
	Name      string                     `json:"name,omitempty"`
	Arguments string                     `json:"arguments"`
	Extra     map[string]json.RawMessage `json:"-"`
}

// ChatResponse is used both for a full response and for a stream chunk.
type ChatResponse struct {
	ID                string                     `json:"id"`
	Object            string                     `json:"object"`
	Created           int64                      `json:"created"`
	Model             string                     `json:"model"`
	Choices           []Choice                   `json:"choices"`
	Usage             *Usage                     `json:"usage,omitempty"`
	SystemFingerprint string                     `json:"system_fingerprint,omitempty"`
	Extra             map[string]json.RawMessage `json:"-"`
}

type Choice struct {
	Index        int                        `json:"index"`
	Message      *Message                   `json:"message,omitempty"`
	Delta        *Message                   `json:"delta,omitempty"`
	FinishReason *string                    `json:"finish_reason"` // no omitempty: chunks carry an explicit null
	Logprobs     json.RawMessage            `json:"logprobs,omitempty"`
	Extra        map[string]json.RawMessage `json:"-"`
}

type Usage struct {
	PromptTokens     int                        `json:"prompt_tokens"`
	CompletionTokens int                        `json:"completion_tokens"`
	TotalTokens      int                        `json:"total_tokens"`
	Extra            map[string]json.RawMessage `json:"-"` // *_tokens_details
}

type Model struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

type ModelList struct {
	Object string  `json:"object"`
	Data   []Model `json:"data"`
}

// APIError is an error in the OpenAI format, plus what the HTTP response needs.
type APIError struct {
	HTTPStatus int    `json:"-"`
	RetryAfter string `json:"-"`
	Message    string `json:"message"`
	Type       string `json:"type"`
	Code       string `json:"code,omitempty"`
	Param      string `json:"param,omitempty"` // the request field at fault, as OpenAI names it
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%d %s: %s", e.HTTPStatus, e.Code, e.Message)
	}
	return fmt.Sprintf("%d: %s", e.HTTPStatus, e.Message)
}

type ErrorBody struct {
	Error *APIError `json:"error"`
}

func (c Content) MarshalJSON() ([]byte, error) {
	switch {
	case c.Text != nil:
		return json.Marshal(*c.Text)
	case c.Parts != nil:
		return json.Marshal(c.Parts)
	default:
		return []byte("null"), nil
	}
}

func (c *Content) UnmarshalJSON(data []byte) error {
	data = bytes.TrimSpace(data)
	*c = Content{}
	switch {
	case bytes.Equal(data, []byte("null")):
		c.Null = true
		return nil
	case len(data) > 0 && data[0] == '"':
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		c.Text = &s
		return nil
	case len(data) > 0 && data[0] == '[':
		parts := []ContentPart{}
		if err := json.Unmarshal(data, &parts); err != nil {
			return err
		}
		c.Parts = parts
		return nil
	default:
		return fmt.Errorf("content must be a string, an array or null, got %.20s", data)
	}
}

// The methods below route each type with Extra through decodeWithExtra/encodeWithExtra.
// The local "shadow" type has the same fields but no methods, which avoids infinite recursion.

func (r ChatRequest) MarshalJSON() ([]byte, error) {
	type shadow ChatRequest
	return encodeWithExtra(shadow(r), r.Extra)
}

func (r *ChatRequest) UnmarshalJSON(data []byte) error {
	type shadow ChatRequest
	return decodeWithExtra(data, (*shadow)(r), &r.Extra)
}

func (m Message) MarshalJSON() ([]byte, error) {
	type shadow Message
	return encodeWithExtra(shadow(m), m.Extra)
}

func (m *Message) UnmarshalJSON(data []byte) error {
	type shadow Message
	return decodeWithExtra(data, (*shadow)(m), &m.Extra)
}

func (p ContentPart) MarshalJSON() ([]byte, error) {
	type shadow ContentPart
	return encodeWithExtra(shadow(p), p.Extra)
}

func (p *ContentPart) UnmarshalJSON(data []byte) error {
	type shadow ContentPart
	return decodeWithExtra(data, (*shadow)(p), &p.Extra)
}

func (r ChatResponse) MarshalJSON() ([]byte, error) {
	type shadow ChatResponse
	return encodeWithExtra(shadow(r), r.Extra)
}

func (r *ChatResponse) UnmarshalJSON(data []byte) error {
	type shadow ChatResponse
	return decodeWithExtra(data, (*shadow)(r), &r.Extra)
}

func (c Choice) MarshalJSON() ([]byte, error) {
	type shadow Choice
	return encodeWithExtra(shadow(c), c.Extra)
}

func (c *Choice) UnmarshalJSON(data []byte) error {
	type shadow Choice
	return decodeWithExtra(data, (*shadow)(c), &c.Extra)
}

func (u Usage) MarshalJSON() ([]byte, error) {
	type shadow Usage
	return encodeWithExtra(shadow(u), u.Extra)
}

func (u *Usage) UnmarshalJSON(data []byte) error {
	type shadow Usage
	return decodeWithExtra(data, (*shadow)(u), &u.Extra)
}

func (o StreamOptions) MarshalJSON() ([]byte, error) {
	type shadow StreamOptions
	return encodeWithExtra(shadow(o), o.Extra)
}

func (o *StreamOptions) UnmarshalJSON(data []byte) error {
	type shadow StreamOptions
	return decodeWithExtra(data, (*shadow)(o), &o.Extra)
}

func (u ImageURL) MarshalJSON() ([]byte, error) {
	type shadow ImageURL
	return encodeWithExtra(shadow(u), u.Extra)
}

func (u *ImageURL) UnmarshalJSON(data []byte) error {
	type shadow ImageURL
	return decodeWithExtra(data, (*shadow)(u), &u.Extra)
}

func (t Tool) MarshalJSON() ([]byte, error) {
	type shadow Tool
	return encodeWithExtra(shadow(t), t.Extra)
}

func (t *Tool) UnmarshalJSON(data []byte) error {
	type shadow Tool
	return decodeWithExtra(data, (*shadow)(t), &t.Extra)
}

func (f FunctionDef) MarshalJSON() ([]byte, error) {
	type shadow FunctionDef
	return encodeWithExtra(shadow(f), f.Extra)
}

func (f *FunctionDef) UnmarshalJSON(data []byte) error {
	type shadow FunctionDef
	return decodeWithExtra(data, (*shadow)(f), &f.Extra)
}

func (c ToolCall) MarshalJSON() ([]byte, error) {
	type shadow ToolCall
	return encodeWithExtra(shadow(c), c.Extra)
}

func (c *ToolCall) UnmarshalJSON(data []byte) error {
	type shadow ToolCall
	return decodeWithExtra(data, (*shadow)(c), &c.Extra)
}

func (f FunctionCall) MarshalJSON() ([]byte, error) {
	type shadow FunctionCall
	return encodeWithExtra(shadow(f), f.Extra)
}

func (f *FunctionCall) UnmarshalJSON(data []byte) error {
	type shadow FunctionCall
	return decodeWithExtra(data, (*shadow)(f), &f.Extra)
}
