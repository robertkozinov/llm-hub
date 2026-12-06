// Package gemini is the adapter for the Gemini API (generateContent and
// streamGenerateContent, ADR 3): the gateway's OpenAI format in, Gemini's to the provider.
package gemini

import (
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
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

// generatedIDPrefix marks tool call ids made up by the gateway: Gemini 2.x gives function
// calls no id, OpenAI clients need one. Such ids are not sent back to Gemini.
const generatedIDPrefix = "call_llmhub_"

var _ provider.Adapter = (*Adapter)(nil)

type Adapter struct {
	client *http.Client
	// Zero means defaults.MaxResponseBytes.
	MaxResponseBytes int64
	// now and newID make answers reproducible in tests; nil means the clock and random ids.
	now   func() time.Time
	newID func() string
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

func (a *Adapter) id() string {
	if a.newID != nil {
		return a.newID()
	}
	b := make([]byte, 12)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (a *Adapter) Chat(ctx context.Context, c provider.Conn, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	body, err := buildRequest(c, req)
	if err != nil {
		return nil, err
	}
	var resp response
	r := request(c, http.MethodPost, modelPath(req.Model)+":generateContent", body)
	if err := httpx.Fetch(ctx, a.client, c, r, readError(c.Code), a.MaxResponseBytes, &resp); err != nil {
		return nil, err
	}
	conv := &converter{newID: a.id}
	return conv.response(resp, a.created(), req.Model, false), nil
}

func (a *Adapter) ListModels(ctx context.Context, c provider.Conn) ([]llm.Model, error) {
	var out []llm.Model
	token := ""
	for {
		q := url.Values{"pageSize": {"1000"}}
		if token != "" {
			q.Set("pageToken", token)
		}
		var page struct {
			Models []struct {
				Name    string   `json:"name"`
				Methods []string `json:"supportedGenerationMethods"`
			} `json:"models"`
			NextPageToken string `json:"nextPageToken"`
		}
		r := request(c, http.MethodGet, "/models?"+q.Encode(), nil)
		if err := httpx.Fetch(ctx, a.client, c, r, readError(c.Code), a.MaxResponseBytes, &page); err != nil {
			return nil, err
		}
		for _, m := range page.Models {
			if !slices.Contains(m.Methods, "generateContent") {
				continue // embeddings, AQA and the like
			}
			out = append(out, llm.Model{ID: strings.TrimPrefix(m.Name, "models/"), Object: "model", OwnedBy: c.Code})
		}
		if page.NextPageToken == "" || page.NextPageToken == token {
			return out, nil
		}
		token = page.NextPageToken
	}
}

// modelPath accepts "gemini-2.5-flash" and "models/gemini-2.5-flash", and tuned models.
func modelPath(model string) string {
	if strings.Contains(model, "/") {
		return "/" + model
	}
	return "/models/" + url.PathEscape(model)
}

func request(c provider.Conn, method, path string, payload any) httpx.Request {
	h := http.Header{}
	if c.APIKey != "" {
		h.Set("x-goog-api-key", c.APIKey) // in a header, not ?key=: URLs end up in logs
	}
	return httpx.Request{Method: method, URL: c.BaseURL + path, Header: h, Payload: payload}
}

// readError reads {"error":{"code":400,"message":"...","status":"INVALID_ARGUMENT"}}.
// Gemini answers a bad key with 400 API_KEY_INVALID; it becomes 401, so that the gateway
// says "check the provider API key" and keys add reports the key as rejected.
func readError(code string) httpx.ReadError {
	return func(status int, header http.Header, data []byte) error {
		e := &provider.UpstreamError{Provider: code, Status: status, RetryAfter: header.Get("Retry-After")}
		fillError(e, data)
		if strings.Contains(string(data), "API_KEY_INVALID") {
			e.Status = http.StatusUnauthorized
		}
		if e.Message == "" {
			e.Message = httpx.FallbackMessage(status, data)
		}
		return e
	}
}

func fillError(e *provider.UpstreamError, data []byte) {
	var body struct {
		Error struct {
			Message string `json:"message"`
			Status  string `json:"status"`
		} `json:"error"`
	}
	if json.Unmarshal(data, &body) == nil {
		e.Message, e.Type = body.Error.Message, body.Error.Status
	}
}

type response struct {
	Candidates []struct {
		Index   int `json:"index"`
		Content struct {
			Parts []struct {
				Text             string `json:"text"`
				Thought          bool   `json:"thought"`
				ThoughtSignature string `json:"thoughtSignature"`
				FunctionCall     *struct {
					ID   string          `json:"id"`
					Name string          `json:"name"`
					Args json.RawMessage `json:"args"`
				} `json:"functionCall"`
			} `json:"parts"`
		} `json:"content"`
		FinishReason   string          `json:"finishReason"`
		LogprobsResult *logprobsResult `json:"logprobsResult"`
	} `json:"candidates"`
	PromptFeedback *struct {
		BlockReason string `json:"blockReason"`
	} `json:"promptFeedback"`
	UsageMetadata *struct {
		PromptTokenCount        int `json:"promptTokenCount"`
		CandidatesTokenCount    int `json:"candidatesTokenCount"`
		CachedContentTokenCount int `json:"cachedContentTokenCount"`
		ThoughtsTokenCount      int `json:"thoughtsTokenCount"`
	} `json:"usageMetadata"`
	ModelVersion string `json:"modelVersion"`
	ResponseID   string `json:"responseId"`
}

// converter turns Gemini answers into OpenAI ones. A stream keeps one converter, so
// that tool call indexes go on across chunks.
type converter struct {
	newID func() string
	tools map[int]int // candidate index -> tool calls so far
	sigs  map[int]int // candidate index -> reasoning_details so far
}

// response converts a whole answer, or one stream chunk when chunk is true.
func (cv *converter) response(r response, created int64, model string, chunk bool) *llm.ChatResponse {
	out := &llm.ChatResponse{
		ID:      r.ResponseID,
		Object:  "chat.completion",
		Created: created,
		Model:   cmp.Or(r.ModelVersion, model),
		Choices: []llm.Choice{},
	}
	if chunk {
		out.Object = "chat.completion.chunk"
	}
	if cv.tools == nil {
		cv.tools, cv.sigs = map[int]int{}, map[int]int{}
	}
	for _, cand := range r.Candidates {
		msg := &llm.Message{}
		if !chunk {
			msg.Role = "assistant"
		}
		var text, reasoning strings.Builder
		var details []convert.ReasoningDetail
		hasText := false
		for _, p := range cand.Content.Parts {
			// A signature on a text or thought part goes back with the model's turn, so that
			// Gemini keeps its reasoning across turns; function calls carry their own.
			if p.ThoughtSignature != "" && p.FunctionCall == nil {
				details = append(details, convert.ReasoningDetail{Type: convert.ReasoningEncrypted,
					Data: p.ThoughtSignature, Format: reasoningFormat, Index: cv.sigs[cand.Index]})
				cv.sigs[cand.Index]++
			}
			switch {
			case p.FunctionCall != nil:
				i := cv.tools[cand.Index]
				cv.tools[cand.Index]++
				tc := llm.ToolCall{
					ID:       cmp.Or(p.FunctionCall.ID, generatedIDPrefix+cv.newID()),
					Type:     "function",
					Function: &llm.FunctionCall{Name: p.FunctionCall.Name, Arguments: string(cmpRaw(p.FunctionCall.Args))},
				}
				if chunk {
					tc.Index = &i
				}
				if p.ThoughtSignature != "" {
					setThoughtSignature(&tc, p.ThoughtSignature)
				}
				msg.ToolCalls = append(msg.ToolCalls, tc)
			case p.Thought:
				reasoning.WriteString(p.Text)
			default:
				text.WriteString(p.Text)
				hasText = true
			}
		}
		switch {
		// Gemini ends a stream with an empty text part next to finishReason; OpenAI sends
		// an empty delta there, so an empty chunk text is no content at all.
		case hasText && (!chunk || text.Len() > 0):
			msg.Content = llm.Content{Text: convert.Ptr(text.String())}
		case !chunk:
			msg.Content = llm.Content{Null: true}
		}
		convert.SetReasoning(msg, reasoning.String(), details)

		choice := llm.Choice{Index: cand.Index, Logprobs: cand.LogprobsResult.openAI()}
		if chunk {
			choice.Delta = msg
		} else {
			choice.Message = msg
		}
		if cand.FinishReason != "" {
			choice.FinishReason = convert.Ptr(finishReason(cand.FinishReason, cv.tools[cand.Index] > 0))
		}
		out.Choices = append(out.Choices, choice)
	}
	if len(r.Candidates) == 0 && r.PromptFeedback != nil && r.PromptFeedback.BlockReason != "" {
		// The prompt itself was blocked: OpenAI has no such answer, the nearest is an
		// empty reply stopped by the content filter.
		msg := &llm.Message{Role: "assistant", Content: llm.Content{Null: true}}
		choice := llm.Choice{FinishReason: convert.Ptr("content_filter")}
		if chunk {
			choice.Delta = msg
		} else {
			choice.Message = msg
		}
		out.Choices = append(out.Choices, choice)
	}
	if u := r.UsageMetadata; u != nil && !chunk {
		out.Usage = usage(r)
	}
	return out
}

// usage: Gemini bills thoughts as output, so they count as completion tokens, as
// OpenAI counts reasoning tokens.
func usage(r response) *llm.Usage {
	u := r.UsageMetadata
	if u == nil {
		return nil
	}
	return convert.Usage(u.PromptTokenCount, u.CandidatesTokenCount+u.ThoughtsTokenCount,
		u.CachedContentTokenCount, 0, u.ThoughtsTokenCount)
}

func finishReason(reason string, toolCalls bool) string {
	switch reason {
	case "STOP":
		if toolCalls {
			return "tool_calls"
		}
		return "stop"
	case "MAX_TOKENS":
		return "length"
	case "SAFETY", "RECITATION", "BLOCKLIST", "PROHIBITED_CONTENT", "SPII", "IMAGE_SAFETY":
		return "content_filter"
	case "MALFORMED_FUNCTION_CALL", "UNEXPECTED_TOOL_CALL":
		return "tool_calls"
	default:
		return "stop"
	}
}

// reasoningFormat marks reasoning_details written by this adapter: only these go back to Gemini.
const reasoningFormat = "google-gemini-v1"

type logprobsResult struct {
	ChosenCandidates []tokenLogprob `json:"chosenCandidates"`
	TopCandidates    []struct {
		Candidates []tokenLogprob `json:"candidates"`
	} `json:"topCandidates"`
}

type tokenLogprob struct {
	Token          string  `json:"token"`
	LogProbability float64 `json:"logProbability"`
}

type openAILogprob struct {
	Token       string          `json:"token"`
	Logprob     float64         `json:"logprob"`
	Bytes       []int           `json:"bytes"`
	TopLogprobs []openAILogprob `json:"top_logprobs,omitempty"`
}

// openAI gives choice.logprobs: {"content":[{token, logprob, bytes, top_logprobs}]}.
// topCandidates are per chosen token, in the same order.
func (lr *logprobsResult) openAI() json.RawMessage {
	if lr == nil || len(lr.ChosenCandidates) == 0 {
		return nil
	}
	content := make([]openAILogprob, len(lr.ChosenCandidates))
	for i, c := range lr.ChosenCandidates {
		content[i] = logprob(c)
		content[i].TopLogprobs = []openAILogprob{}
		if i < len(lr.TopCandidates) {
			for _, top := range lr.TopCandidates[i].Candidates {
				content[i].TopLogprobs = append(content[i].TopLogprobs, logprob(top))
			}
		}
	}
	return convert.Raw(map[string]any{"content": content})
}

func logprob(t tokenLogprob) openAILogprob {
	b := make([]int, len(t.Token))
	for i := range len(t.Token) {
		b[i] = int(t.Token[i])
	}
	return openAILogprob{Token: t.Token, Logprob: t.LogProbability, Bytes: b}
}

// The thought signature of a function call travels in the tool call as Google's own
// OpenAI-compatible API puts it: extra_content.google.thought_signature.
func setThoughtSignature(tc *llm.ToolCall, sig string) {
	tc.Extra = map[string]json.RawMessage{
		"extra_content": convert.Raw(map[string]any{"google": map[string]string{"thought_signature": sig}}),
	}
}

func thoughtSignature(tc llm.ToolCall) string {
	var ec struct {
		Google struct {
			ThoughtSignature string `json:"thought_signature"`
		} `json:"google"`
	}
	json.Unmarshal(tc.Extra["extra_content"], &ec)
	return ec.Google.ThoughtSignature
}

// cmpRaw gives tool call arguments as OpenAI does: compact JSON. Gemini indents them,
// and some clients compare argument strings.
func cmpRaw(raw json.RawMessage) json.RawMessage {
	if len(raw) == 0 {
		return json.RawMessage("{}")
	}
	var buf bytes.Buffer
	if err := json.Compact(&buf, raw); err != nil {
		return raw
	}
	return buf.Bytes()
}
