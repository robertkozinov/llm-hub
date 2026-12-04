package anthropic

import (
	"cmp"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/convert"
)

// reasoningFormat marks reasoning_details written by this adapter: only these go back
// to Anthropic as thinking blocks.
const reasoningFormat = "anthropic-claude-v1"

// unsupported are OpenAI parameters the Messages API has no equivalent for (ADR 12).
// n and seed are fields of llm.ChatRequest and are checked apart.
var unsupported = []string{
	"logit_bias", "logprobs", "top_logprobs", "presence_penalty", "frequency_penalty",
	"audio", "modalities", "prediction", "web_search_options",
}

// handled are OpenAI parameters in Extra that buildRequest translates itself.
var handled = []string{"reasoning_effort", "user", "parallel_tool_calls"}

// buildRequest turns an OpenAI request into a Messages API body. The body is a map:
// fields the gateway does not know are passed to Anthropic as they came (ADR 12), and
// the map's sorted keys keep the encoding stable.
func buildRequest(c provider.Conn, req *llm.ChatRequest, stream bool) (map[string]any, error) {
	body := map[string]any{}
	for k, raw := range req.Extra {
		switch {
		case slices.Contains(unsupported, k):
			if !convert.IsNoop(raw) && !(k == "modalities" && string(raw) == `["text"]`) {
				return nil, provider.Unsupported(c.Code, k)
			}
		case slices.Contains(handled, k):
		default:
			body[k] = raw
		}
	}
	if req.N != nil && *req.N > 1 {
		return nil, provider.Unsupported(c.Code, "n")
	}
	if req.Seed != nil {
		return nil, provider.Unsupported(c.Code, "seed")
	}

	body["model"] = req.Model
	body["max_tokens"] = maxTokens(c, req)
	if stream {
		body["stream"] = true
	}
	if req.Temperature != nil {
		body["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		body["top_p"] = *req.TopP
	}
	stop, err := convert.Stop(req.Stop)
	if err != nil {
		return nil, err
	}
	if len(stop) > 0 {
		body["stop_sequences"] = stop
	}
	if raw, ok := req.Extra["user"]; ok && !convert.IsNoop(raw) {
		body["metadata"] = map[string]json.RawMessage{"user_id": raw}
	}

	outputConfig := map[string]json.RawMessage{}
	if raw, ok := body["output_config"].(json.RawMessage); ok {
		json.Unmarshal(raw, &outputConfig) // the client's own output_config: ours is added to it
	}
	if raw, ok := req.Extra["reasoning_effort"]; ok && !convert.IsNoop(raw) {
		outputConfig["effort"] = raw
	}
	switch rf := convert.ParseResponseFormat(req.ResponseFormat); rf.Type {
	case "", "text":
	case "json_schema":
		outputConfig["format"] = convert.Raw(map[string]json.RawMessage{"type": convert.Raw("json_schema"), "schema": rf.Schema})
	default:
		return nil, provider.Unsupported(c.Code, "response_format")
	}
	if len(outputConfig) > 0 {
		body["output_config"] = outputConfig
	}

	if len(req.Tools) > 0 {
		body["tools"] = tools(req.Tools)
	}
	if tc := toolChoice(req); tc != nil {
		body["tool_choice"] = tc
	}

	system, messages, err := convertMessages(req.Messages)
	if err != nil {
		return nil, err
	}
	if len(system) > 0 {
		body["system"] = system
	}
	body["messages"] = messages
	return body, nil
}

// maxTokens: Anthropic requires max_tokens. Without one from the client, the model's
// output limit from the catalog is the closest to OpenAI's "as long as needed".
func maxTokens(c provider.Conn, req *llm.ChatRequest) int {
	for _, v := range []*int{req.MaxCompletionTokens, req.MaxTokens} {
		if v != nil {
			return *v
		}
	}
	return cmp.Or(c.ModelMaxOutput, defaults.AnthropicMaxTokens)
}

func tools(in []llm.Tool) []map[string]any {
	out := make([]map[string]any, 0, len(in))
	for _, t := range in {
		m := map[string]any{}
		copyRaw(m, t.Extra) // cache_control, or a whole server tool like web_search
		if t.Type != "function" {
			m["type"] = t.Type // Anthropic's own tool, passed as is
			out = append(out, m)
			continue
		}
		copyRaw(m, t.Function.Extra)
		m["name"] = t.Function.Name
		if t.Function.Description != "" {
			m["description"] = t.Function.Description
		}
		m["input_schema"] = t.Function.Parameters
		if len(t.Function.Parameters) == 0 {
			m["input_schema"] = json.RawMessage(`{"type":"object","properties":{}}`)
		}
		if t.Function.Strict != nil {
			m["strict"] = *t.Function.Strict
		}
		out = append(out, m)
	}
	return out
}

func toolChoice(req *llm.ChatRequest) any {
	parallel := req.Extra["parallel_tool_calls"]
	noParallel := string(parallel) == "false"
	tc := convert.ParseToolChoice(req.ToolChoice)
	var m map[string]any
	switch tc.Mode {
	case "auto":
		m = map[string]any{"type": "auto"}
	case "none":
		return map[string]any{"type": "none"}
	case "required":
		m = map[string]any{"type": "any"}
	case "function":
		m = map[string]any{"type": "tool", "name": tc.Function}
	case "":
		if tc.Raw != nil {
			return tc.Raw // Anthropic's own form
		}
		if !noParallel || len(req.Tools) == 0 {
			return nil
		}
		m = map[string]any{"type": "auto"}
	default:
		return tc.Raw
	}
	if noParallel {
		m["disable_parallel_tool_use"] = true
	}
	return m
}

type message struct {
	Role    string `json:"role"`
	Content []any  `json:"content"`
}

// convertMessages hoists the leading system and developer messages into "system";
// later ones stay in place as system messages, which recent models accept. Tool results
// that follow each other go into one user message, as Anthropic asks.
func convertMessages(in []llm.Message) ([]any, []message, error) {
	var system []any
	var out []message
	toolTurn := false // out's last message holds tool results
	for i, m := range in {
		switch m.Role {
		case "system", "developer":
			blocks, err := contentBlocks(m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			if len(out) == 0 {
				system = append(system, blocks...)
				continue
			}
			out = append(out, message{Role: "system", Content: blocks})
			toolTurn = false
		case "assistant":
			blocks, err := assistantBlocks(m, i)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, message{Role: "assistant", Content: blocks})
			toolTurn = false
		case "tool":
			blocks, err := contentBlocks(m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			result := map[string]any{"type": "tool_result", "tool_use_id": m.ToolCallID}
			if len(blocks) > 0 {
				result["content"] = blocks
			}
			if toolTurn {
				last := &out[len(out)-1]
				last.Content = append(last.Content, result)
				continue
			}
			out = append(out, message{Role: "user", Content: []any{result}})
			toolTurn = true
		default: // "user", and any role Anthropic may know better than we do
			blocks, err := contentBlocks(m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			out = append(out, message{Role: m.Role, Content: blocks})
			toolTurn = false
		}
	}
	return system, out, nil
}

func assistantBlocks(m llm.Message, i int) ([]any, error) {
	var pc providerContent
	if raw, ok := m.Extra["provider_content"]; ok && json.Unmarshal(raw, &pc) == nil && pc.Format == reasoningFormat {
		blocks := make([]any, len(pc.Content))
		for j, b := range pc.Content {
			blocks[j] = b
		}
		return blocks, nil // the turn as Anthropic gave it: thinking, text, tool calls and server tools
	}
	var blocks []any
	// Thinking goes first and unchanged, or Anthropic rejects a turn with tool calls.
	for _, d := range convert.Reasoning(m) {
		if d.Format != "" && d.Format != reasoningFormat {
			continue // another provider's reasoning means nothing to Anthropic
		}
		switch d.Type {
		case convert.ReasoningText:
			if d.Signature != "" {
				blocks = append(blocks, map[string]any{"type": "thinking", "thinking": d.Text, "signature": d.Signature})
			}
		case convert.ReasoningEncrypted:
			blocks = append(blocks, map[string]any{"type": "redacted_thinking", "data": d.Data})
		}
	}
	text, err := contentBlocks(m.Content, i)
	if err != nil {
		return nil, err
	}
	blocks = append(blocks, text...)
	for j, tc := range m.ToolCalls {
		if tc.Function == nil {
			continue
		}
		input := json.RawMessage(strings.TrimSpace(tc.Function.Arguments))
		if len(input) == 0 {
			input = json.RawMessage("{}")
		}
		if !json.Valid(input) {
			return nil, convert.BadRequest("invalid_tool_arguments", fmt.Sprintf("messages[%d].tool_calls[%d].function.arguments", i, j),
				"tool call arguments must be JSON")
		}
		blocks = append(blocks, map[string]any{"type": "tool_use", "id": tc.ID, "name": tc.Function.Name, "input": input})
	}
	return blocks, nil
}

// contentBlocks turns a content into Anthropic blocks. Empty text is left out: Anthropic
// rejects empty text blocks, and an assistant turn with only tool calls has content "".
func contentBlocks(c llm.Content, i int) ([]any, error) {
	out := []any{}
	if c.Text != nil {
		if *c.Text != "" {
			out = append(out, map[string]any{"type": "text", "text": *c.Text})
		}
		return out, nil
	}
	for j, p := range c.Parts {
		b, err := partBlock(p, fmt.Sprintf("messages[%d].content[%d]", i, j))
		if err != nil {
			return nil, err
		}
		if b != nil {
			out = append(out, b)
		}
	}
	return out, nil
}

func partBlock(p llm.ContentPart, param string) (map[string]any, error) {
	m := map[string]any{}
	switch p.Type {
	case "text", "refusal":
		if p.Text == "" {
			return nil, nil
		}
		m["type"], m["text"] = "text", p.Text
	case "image_url":
		if p.ImageURL == nil {
			return nil, convert.BadRequest("invalid_value", param, "image_url part without image_url")
		}
		m["type"], m["source"] = "image", source(p.ImageURL.URL)
	case "file":
		var f struct {
			FileData string `json:"file_data"`
			FileID   string `json:"file_id"`
		}
		json.Unmarshal(p.Extra["file"], &f)
		m["type"] = "document"
		if f.FileID != "" {
			m["source"] = map[string]any{"type": "file", "file_id": f.FileID}
		} else {
			m["source"] = source(f.FileData)
		}
		copyRaw(m, without(p.Extra, "file"))
		return m, nil
	case "input_audio":
		return nil, provider.Unsupported("anthropic", param)
	default:
		// Anthropic's own blocks (document, search_result, ...) pass as they came.
		copyRaw(m, p.Extra)
		m["type"] = p.Type
		if p.Text != "" {
			m["text"] = p.Text
		}
		return m, nil
	}
	copyRaw(m, p.Extra) // cache_control
	return m, nil
}

func source(url string) map[string]any {
	if mime, data, ok := convert.DataURL(url); ok {
		return map[string]any{"type": "base64", "media_type": mime, "data": data}
	}
	return map[string]any{"type": "url", "url": url}
}

func without(m map[string]json.RawMessage, key string) map[string]json.RawMessage {
	out := maps.Clone(m)
	delete(out, key)
	return out
}

func copyRaw(dst map[string]any, src map[string]json.RawMessage) {
	for k, v := range src {
		dst[k] = v
	}
}
