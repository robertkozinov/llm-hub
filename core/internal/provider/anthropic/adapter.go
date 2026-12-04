// Package anthropic is the adapter for Anthropic's Messages API (ADR 3): the gateway's
// OpenAI format in, Anthropic's format to the provider, and back.
package anthropic

import (
	"context"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/convert"
	"github.com/robertkozinov/llm-hub/core/internal/provider/httpx"
)

// apiVersion stays at 2023-06-01: 2026-10-21 rejects temperature and top_p on every
// model, and OpenAI clients send them. Whether a model takes them is the provider's call.
const apiVersion = "2023-06-01"

var _ provider.Adapter = (*Adapter)(nil)

type Adapter struct {
	client *http.Client
	// Zero means defaults.MaxResponseBytes.
	MaxResponseBytes int64
	// now is the clock for "created"; nil means time.Now.
	now func() time.Time
}

func New(client *http.Client) *Adapter {
	return &Adapter{client: client}
}

func (a *Adapter) created() int64 {
	if a.now != nil {
		return a.now().Unix()
	}
	return time.Now().Unix()
}

func (a *Adapter) Chat(ctx context.Context, c provider.Conn, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	body, err := buildRequest(c, req, false)
	if err != nil {
		return nil, err
	}
	var resp response
	r := request(c, http.MethodPost, "/messages", body)
	if err := httpx.Fetch(ctx, a.client, c, r, readError(c.Code), a.MaxResponseBytes, &resp); err != nil {
		return nil, err
	}
	return resp.toOpenAI(a.created()), nil
}

func (a *Adapter) ListModels(ctx context.Context, c provider.Conn) ([]llm.Model, error) {
	var out []llm.Model
	after := ""
	for {
		q := url.Values{"limit": {"1000"}}
		if after != "" {
			q.Set("after_id", after)
		}
		var page struct {
			Data []struct {
				ID        string    `json:"id"`
				CreatedAt time.Time `json:"created_at"`
			} `json:"data"`
			HasMore bool   `json:"has_more"`
			LastID  string `json:"last_id"`
		}
		r := request(c, http.MethodGet, "/models?"+q.Encode(), nil)
		if err := httpx.Fetch(ctx, a.client, c, r, readError(c.Code), a.MaxResponseBytes, &page); err != nil {
			return nil, err
		}
		for _, m := range page.Data {
			out = append(out, llm.Model{ID: m.ID, Object: "model", Created: m.CreatedAt.Unix(), OwnedBy: c.Code})
		}
		if !page.HasMore || page.LastID == "" || page.LastID == after {
			return out, nil
		}
		after = page.LastID
	}
}

func request(c provider.Conn, method, path string, payload any) httpx.Request {
	h := http.Header{}
	h.Set("anthropic-version", apiVersion)
	if c.APIKey != "" {
		h.Set("x-api-key", c.APIKey)
	}
	return httpx.Request{Method: method, URL: c.BaseURL + path, Header: h, Payload: payload}
}

// readError reads {"type":"error","error":{"type":"...","message":"..."}}.
func readError(code string) httpx.ReadError {
	return func(status int, header http.Header, data []byte) error {
		e := &provider.UpstreamError{Provider: code, Status: status, RetryAfter: header.Get("Retry-After")}
		fillError(e, data)
		if e.Message == "" {
			e.Message = httpx.FallbackMessage(status, data)
		}
		return e
	}
}

func fillError(e *provider.UpstreamError, data []byte) {
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil {
		e.Type, e.Message = body.Error.Type, body.Error.Message
	}
}

type block struct {
	Type      string          `json:"type"`
	Text      string          `json:"text"`
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Input     json.RawMessage `json:"input"`
	Thinking  string          `json:"thinking"`
	Signature string          `json:"signature"`
	Data      string          `json:"data"`
}

type usage struct {
	InputTokens              int `json:"input_tokens"`
	OutputTokens             int `json:"output_tokens"`
	CacheCreationInputTokens int `json:"cache_creation_input_tokens"`
	CacheReadInputTokens     int `json:"cache_read_input_tokens"`
}

// openAI counts cached tokens into the prompt; Anthropic counts them apart.
func (u usage) openAI() *llm.Usage {
	prompt := u.InputTokens + u.CacheReadInputTokens + u.CacheCreationInputTokens
	return convert.Usage(prompt, u.OutputTokens, u.CacheReadInputTokens, u.CacheCreationInputTokens, 0)
}

type response struct {
	ID         string            `json:"id"`
	Model      string            `json:"model"`
	Content    []json.RawMessage `json:"content"`
	StopReason string            `json:"stop_reason"`
	Usage      usage             `json:"usage"`
}

func (r response) toOpenAI(created int64) *llm.ChatResponse {
	msg := llm.Message{Role: "assistant"}
	var text, reasoning strings.Builder
	var details []convert.ReasoningDetail
	hasText := false
	for _, raw := range r.Content {
		var b block
		json.Unmarshal(raw, &b)
		switch b.Type {
		case "text":
			text.WriteString(b.Text)
			hasText = true
		case "thinking":
			reasoning.WriteString(b.Thinking)
			details = append(details, convert.ReasoningDetail{Type: convert.ReasoningText, Text: b.Thinking,
				Signature: b.Signature, Format: reasoningFormat, Index: len(details)})
		case "redacted_thinking":
			details = append(details, convert.ReasoningDetail{Type: convert.ReasoningEncrypted, Data: b.Data,
				Format: reasoningFormat, Index: len(details)})
		case "tool_use":
			msg.ToolCalls = append(msg.ToolCalls, llm.ToolCall{ID: b.ID, Type: "function",
				Function: &llm.FunctionCall{Name: b.Name, Arguments: string(b.Input)}})
		}
	}
	if hasText {
		msg.Content = llm.Content{Text: convert.Ptr(text.String())}
	} else {
		msg.Content = llm.Content{Null: true}
	}
	convert.SetReasoning(&msg, reasoning.String(), details)
	setProviderContent(&msg, r.Content)
	return &llm.ChatResponse{
		ID:      r.ID,
		Object:  "chat.completion",
		Created: created,
		Model:   r.Model,
		Choices: []llm.Choice{{Index: 0, Message: &msg, FinishReason: convert.Ptr(finishReason(r.StopReason))}},
		Usage:   r.Usage.openAI(),
	}
}

// ownBlocks are the blocks the OpenAI format can hold. Any other block comes from a server
// tool (web search, code execution, MCP): Anthropic ran it, the client must not, and the
// next turn must carry it back as it was.
var ownBlocks = []string{"text", "thinking", "redacted_thinking", "tool_use"}

// setProviderContent keeps Anthropic's whole content in the message when it has server
// tool blocks: {"format":"anthropic-claude-v1","content":[...]}. A client sending the
// message back gets the turn replayed exactly, citations included.
func setProviderContent(m *llm.Message, content []json.RawMessage) {
	for _, raw := range content {
		var b struct {
			Type string `json:"type"`
		}
		json.Unmarshal(raw, &b)
		if !slices.Contains(ownBlocks, b.Type) {
			if m.Extra == nil {
				m.Extra = map[string]json.RawMessage{}
			}
			m.Extra["provider_content"] = convert.Raw(providerContent{Format: reasoningFormat, Content: content})
			return
		}
	}
}

type providerContent struct {
	Format  string            `json:"format"`
	Content []json.RawMessage `json:"content"`
}

func finishReason(stop string) string {
	switch stop {
	case "max_tokens", "model_context_window_exceeded":
		return "length"
	case "tool_use":
		return "tool_calls"
	case "refusal":
		return "content_filter"
	default: // end_turn, stop_sequence, pause_turn
		return "stop"
	}
}
