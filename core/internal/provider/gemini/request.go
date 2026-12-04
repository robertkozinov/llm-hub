package gemini

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/convert"
)

// unsupported are OpenAI parameters generateContent has no equivalent for (ADR 12).
var unsupported = []string{"logit_bias", "audio", "modalities", "prediction", "web_search_options", "store", "metadata"}

// handled are OpenAI parameters in Extra that buildRequest translates itself. Gemini has
// no user and always may call functions in parallel, so those two change nothing.
var handled = []string{"reasoning_effort", "presence_penalty", "frequency_penalty", "parallel_tool_calls", "user",
	"logprobs", "top_logprobs"}

type part = map[string]any

type content struct {
	Role  string `json:"role,omitempty"`
	Parts []part `json:"parts"`
}

// buildRequest turns an OpenAI request into a generateContent body. Fields the gateway
// does not know go to Gemini as they came (ADR 12); a client's own generationConfig
// is merged with the one built here, ours winning.
func buildRequest(c provider.Conn, req *llm.ChatRequest) (map[string]any, error) {
	body := map[string]any{}
	gen := map[string]any{}
	for k, raw := range req.Extra {
		switch {
		case slices.Contains(unsupported, k):
			if !convert.IsNoop(raw) && !(k == "modalities" && string(raw) == `["text"]`) {
				return nil, provider.Unsupported(c.Code, k)
			}
		case k == "generationConfig":
			var own map[string]json.RawMessage
			json.Unmarshal(raw, &own)
			for k, v := range own {
				gen[k] = v
			}
		case slices.Contains(handled, k):
		default:
			body[k] = raw
		}
	}

	if req.Temperature != nil {
		gen["temperature"] = *req.Temperature
	}
	if req.TopP != nil {
		gen["topP"] = *req.TopP
	}
	if v := req.MaxCompletionTokens; v != nil {
		gen["maxOutputTokens"] = *v
	} else if v := req.MaxTokens; v != nil {
		gen["maxOutputTokens"] = *v
	}
	if req.N != nil && *req.N > 1 {
		gen["candidateCount"] = *req.N
	}
	if req.Seed != nil {
		gen["seed"] = *req.Seed
	}
	for openai, gemini := range map[string]string{"presence_penalty": "presencePenalty", "frequency_penalty": "frequencyPenalty"} {
		if raw, ok := req.Extra[openai]; ok && !convert.IsNoop(raw) {
			gen[gemini] = raw
		}
	}
	if string(req.Extra["logprobs"]) == "true" {
		gen["responseLogprobs"] = true
		if raw, ok := req.Extra["top_logprobs"]; ok && !convert.IsNoop(raw) {
			gen["logprobs"] = raw
		}
	}
	stop, err := convert.Stop(req.Stop)
	if err != nil {
		return nil, err
	}
	if len(stop) > 0 {
		gen["stopSequences"] = stop
	}
	switch rf := convert.ParseResponseFormat(req.ResponseFormat); rf.Type {
	case "", "text":
	case "json_object":
		gen["responseMimeType"] = "application/json"
	case "json_schema":
		gen["responseMimeType"] = "application/json"
		gen["responseJsonSchema"] = rf.Schema
	default:
		return nil, provider.Unsupported(c.Code, "response_format")
	}
	if raw, ok := req.Extra["reasoning_effort"]; ok && !convert.IsNoop(raw) {
		var effort string
		json.Unmarshal(raw, &effort)
		gen["thinkingConfig"] = thinkingConfig(req.Model, effort)
	}
	if len(gen) > 0 {
		body["generationConfig"] = gen
	}

	if decls := functionDeclarations(req.Tools); len(decls) > 0 {
		body["tools"] = append([]any{map[string]any{"functionDeclarations": decls}}, otherTools(req.Tools)...)
	} else if other := otherTools(req.Tools); len(other) > 0 {
		body["tools"] = other
	}
	if tc := toolConfig(req.ToolChoice); tc != nil {
		body["toolConfig"] = tc
	}

	system, contents, err := convertMessages(c.Code, req.Messages)
	if err != nil {
		return nil, err
	}
	if len(system) > 0 {
		body["systemInstruction"] = content{Parts: system}
	}
	body["contents"] = contents
	return body, nil
}

// thinkingConfig: Gemini 3 takes a thinking level, Gemini 2.5 a token budget.
// Thoughts are asked for so that the client gets them as reasoning.
func thinkingConfig(model, effort string) map[string]any {
	if effort == "none" {
		return map[string]any{"thinkingBudget": 0}
	}
	tc := map[string]any{"includeThoughts": true}
	if strings.HasPrefix(strings.TrimPrefix(model, "models/"), "gemini-2") {
		budgets := map[string]int{"minimal": 512, "low": 1024, "medium": 8192, "high": 24576}
		if b, ok := budgets[effort]; ok {
			tc["thinkingBudget"] = b
			return tc
		}
	}
	tc["thinkingLevel"] = effort
	return tc
}

func functionDeclarations(tools []llm.Tool) []map[string]any {
	var out []map[string]any
	for _, t := range tools {
		if t.Type != "function" {
			continue
		}
		d := map[string]any{"name": t.Function.Name}
		if t.Function.Description != "" {
			d["description"] = t.Function.Description
		}
		// parametersJsonSchema takes JSON Schema as clients write it; "parameters"
		// would want Gemini's OpenAPI subset.
		if len(t.Function.Parameters) > 0 {
			d["parametersJsonSchema"] = t.Function.Parameters
		}
		out = append(out, d)
	}
	return out
}

// otherTools are Gemini's own tools ({"type":"google_search", "google_search":{}}):
// the type is dropped and the rest passed as is.
func otherTools(tools []llm.Tool) []any {
	var out []any
	for _, t := range tools {
		if t.Type == "function" {
			continue
		}
		out = append(out, t.Extra)
	}
	return out
}

func toolConfig(raw json.RawMessage) any {
	tc := convert.ParseToolChoice(raw)
	var fc map[string]any
	switch tc.Mode {
	case "auto":
		fc = map[string]any{"mode": "AUTO"}
	case "none":
		fc = map[string]any{"mode": "NONE"}
	case "required":
		fc = map[string]any{"mode": "ANY"}
	case "function":
		fc = map[string]any{"mode": "ANY", "allowedFunctionNames": []string{tc.Function}}
	default:
		return nil
	}
	return map[string]any{"functionCallingConfig": fc}
}

// convertMessages: system and developer messages become systemInstruction; tool results
// become functionResponse parts of a user turn. Turns of the same role that follow each
// other are merged, as Gemini wants a reply to every function call in one turn.
func convertMessages(code string, in []llm.Message) ([]part, []content, error) {
	var system []part
	var out []content
	names := map[string]string{} // tool call id -> function name, for functionResponse
	add := func(role string, parts []part) {
		if len(parts) == 0 {
			return
		}
		if n := len(out); n > 0 && out[n-1].Role == role {
			out[n-1].Parts = append(out[n-1].Parts, parts...)
			return
		}
		out = append(out, content{Role: role, Parts: parts})
	}
	for i, m := range in {
		switch m.Role {
		case "system", "developer":
			parts, err := contentParts(code, m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			system = append(system, parts...)
		case "assistant":
			parts, err := contentParts(code, m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			for j, tc := range m.ToolCalls {
				if tc.Function == nil {
					continue
				}
				p, err := functionCall(tc, fmt.Sprintf("messages[%d].tool_calls[%d]", i, j))
				if err != nil {
					return nil, nil, err
				}
				names[tc.ID] = tc.Function.Name
				parts = append(parts, p)
			}
			signText(parts, m)
			add("model", parts)
		case "tool":
			name := cmp.Or(names[m.ToolCallID], m.Name)
			fr := map[string]any{"name": name, "response": toolResponse(convert.Text(m.Content))}
			if m.ToolCallID != "" && !strings.HasPrefix(m.ToolCallID, generatedIDPrefix) {
				fr["id"] = m.ToolCallID
			}
			add("user", []part{{"functionResponse": fr}})
		default:
			parts, err := contentParts(code, m.Content, i)
			if err != nil {
				return nil, nil, err
			}
			add("user", parts)
		}
	}
	return system, out, nil
}

// signText puts back the last thought signature Gemini gave with the text of this turn.
// The gateway joins the text into one part, so the signature goes on the last text part.
func signText(parts []part, m llm.Message) {
	sig := ""
	for _, d := range convert.Reasoning(m) {
		if d.Format == reasoningFormat && d.Type == convert.ReasoningEncrypted && d.Data != "" {
			sig = d.Data
		}
	}
	if sig == "" {
		return
	}
	for i := len(parts) - 1; i >= 0; i-- {
		if _, ok := parts[i]["text"]; ok {
			parts[i]["thoughtSignature"] = sig
			return
		}
	}
}

func functionCall(tc llm.ToolCall, param string) (part, error) {
	args := json.RawMessage(strings.TrimSpace(tc.Function.Arguments))
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	if !json.Valid(args) {
		return nil, convert.BadRequest("invalid_tool_arguments", param+".function.arguments", "tool call arguments must be JSON")
	}
	fc := map[string]any{"name": tc.Function.Name, "args": args}
	if tc.ID != "" && !strings.HasPrefix(tc.ID, generatedIDPrefix) {
		fc["id"] = tc.ID
	}
	p := part{"functionCall": fc}
	// Gemini 3 rejects a function call sent back without its thought signature.
	if sig := thoughtSignature(tc); sig != "" {
		p["thoughtSignature"] = sig
	}
	return p, nil
}

// toolResponse: Gemini wants an object. A JSON object result goes as is, anything
// else under "result".
func toolResponse(text string) any {
	trimmed := strings.TrimSpace(text)
	if strings.HasPrefix(trimmed, "{") && json.Valid([]byte(trimmed)) {
		return json.RawMessage(trimmed)
	}
	return map[string]string{"result": text}
}

func contentParts(code string, c llm.Content, i int) ([]part, error) {
	if c.Text != nil {
		if *c.Text == "" {
			return nil, nil
		}
		return []part{{"text": *c.Text}}, nil
	}
	var out []part
	for j, p := range c.Parts {
		param := fmt.Sprintf("messages[%d].content[%d]", i, j)
		switch p.Type {
		case "text", "refusal":
			if p.Text != "" {
				out = append(out, part{"text": p.Text})
			}
		case "image_url":
			if p.ImageURL == nil {
				return nil, convert.BadRequest("invalid_value", param, "image_url part without image_url")
			}
			mime, data, ok := convert.DataURL(p.ImageURL.URL)
			if !ok {
				// Gemini takes only uploaded files or inline data (ADR 3).
				return nil, convert.BadRequest("unsupported_parameter", param+".image_url.url",
					code+" accepts images only as data URLs (data:image/png;base64,...), not links")
			}
			out = append(out, part{"inlineData": map[string]string{"mimeType": mime, "data": data}})
		case "file":
			var f struct {
				FileData string `json:"file_data"`
			}
			json.Unmarshal(p.Extra["file"], &f)
			mime, data, ok := convert.DataURL(f.FileData)
			if !ok {
				return nil, convert.BadRequest("unsupported_parameter", param+".file",
					code+" accepts files only as data URLs in file_data")
			}
			out = append(out, part{"inlineData": map[string]string{"mimeType": mime, "data": data}})
		case "input_audio":
			var a struct {
				Data   string `json:"data"`
				Format string `json:"format"`
			}
			json.Unmarshal(p.Extra["input_audio"], &a)
			out = append(out, part{"inlineData": map[string]string{"mimeType": "audio/" + a.Format, "data": a.Data}})
		default:
			// Gemini's own parts (fileData, ...) pass as they came, without "type".
			raw := map[string]any{}
			for k, v := range p.Extra {
				raw[k] = v
			}
			out = append(out, raw)
		}
	}
	return out, nil
}
