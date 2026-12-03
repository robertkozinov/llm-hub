package anthropic

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/convert"
	"github.com/robertkozinov/llm-hub/core/internal/provider/httpx"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

func (a *Adapter) ChatStream(ctx context.Context, c provider.Conn, req *llm.ChatRequest) (provider.Stream, error) {
	body, err := buildRequest(c, req, true)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	resp, err := httpx.Do(ctx, cancel, a.client, c, request(c, http.MethodPost, "/messages", body), readError(c.Code))
	if err != nil {
		cancel(nil)
		return nil, err
	}
	idle := httpx.WatchIdle(resp.Body, c, cancel)
	return &stream{
		provider: c.Code,
		ctx:      ctx,
		cancel:   cancel,
		body:     resp.Body,
		idle:     idle,
		events:   sse.NewReader(idle, 0),
		created:  a.created(),
		blocks:   map[int]blockState{},
	}, nil
}

// stream turns Anthropic's events into OpenAI chunks. One event gives at most one
// chunk, except message_stop, after which the usage chunk follows.
type stream struct {
	provider string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	body     io.ReadCloser
	idle     *httpx.IdleReader
	events   *sse.Reader

	id      string
	model   string
	created int64
	usage   usage
	blocks  map[int]blockState // by Anthropic's content block index
	tools   int                // tool_use blocks so far: the OpenAI tool call index
	thought int                // thinking blocks so far: the reasoning_details index
	done    bool               // message_stop seen: the usage chunk is next, then io.EOF
	sentEnd bool
}

type blockState struct {
	kind  string
	index int // tool call index or reasoning_details index
}

type event struct {
	Type    string          `json:"type"`
	Index   int             `json:"index"`
	Message response        `json:"message"`
	Block   block           `json:"content_block"`
	Delta   json.RawMessage `json:"delta"`
	Usage   *usage          `json:"usage"`
	Error   json.RawMessage `json:"error"`
}

type delta struct {
	Type        string `json:"type"`
	Text        string `json:"text"`
	PartialJSON string `json:"partial_json"`
	Thinking    string `json:"thinking"`
	Signature   string `json:"signature"`
	StopReason  string `json:"stop_reason"`
}

func (s *stream) Recv() (*llm.ChatResponse, error) {
	for {
		if s.done {
			if s.sentEnd {
				return nil, io.EOF
			}
			s.sentEnd = true
			ch := s.chunk(nil, nil)
			ch.Choices = []llm.Choice{}
			ch.Usage = s.usage.openAI()
			return ch, nil
		}
		// Data already buffered must not be handed out after a cancel or an idle timeout.
		if s.ctx.Err() != nil {
			return nil, s.wrap(s.ctx.Err())
		}
		ev, err := s.events.Next()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF // the stream must end with message_stop
		}
		if err != nil {
			return nil, s.wrap(err)
		}
		data := bytes.TrimSpace(ev.Data)
		if len(data) == 0 {
			continue
		}
		var e event
		if err := json.Unmarshal(data, &e); err != nil {
			return nil, fmt.Errorf("%s: decode stream event: %w", s.provider, err)
		}
		ch, err := s.handle(e)
		if err != nil {
			return nil, err
		}
		if ch != nil {
			return ch, nil
		}
	}
}

func (s *stream) handle(e event) (*llm.ChatResponse, error) {
	switch e.Type {
	case "message_start":
		s.id, s.model, s.usage = e.Message.ID, e.Message.Model, e.Message.Usage
		return s.chunk(&llm.Message{Role: "assistant", Content: llm.Content{Text: convert.Ptr("")}}, nil), nil

	case "content_block_start":
		switch e.Block.Type {
		case "tool_use":
			i := s.tools
			s.tools++
			s.blocks[e.Index] = blockState{kind: "tool_use", index: i}
			return s.chunk(&llm.Message{ToolCalls: []llm.ToolCall{{Index: &i, ID: e.Block.ID, Type: "function",
				Function: &llm.FunctionCall{Name: e.Block.Name}}}}, nil), nil
		case "thinking":
			s.blocks[e.Index] = blockState{kind: "thinking", index: s.thought}
			s.thought++
		case "redacted_thinking":
			d := convert.ReasoningDetail{Type: convert.ReasoningEncrypted, Data: e.Block.Data, Format: reasoningFormat, Index: s.thought}
			s.thought++
			var m llm.Message
			convert.SetReasoning(&m, "", []convert.ReasoningDetail{d})
			return s.chunk(&m, nil), nil
		}
		return nil, nil

	case "content_block_delta":
		var d delta
		json.Unmarshal(e.Delta, &d)
		st := s.blocks[e.Index]
		if d.Text == "" && d.PartialJSON == "" && d.Thinking == "" && d.Signature == "" {
			return nil, nil // the first input_json_delta is often empty
		}
		switch d.Type {
		case "text_delta":
			return s.chunk(&llm.Message{Content: llm.Content{Text: &d.Text}}, nil), nil
		case "input_json_delta":
			i := st.index
			return s.chunk(&llm.Message{ToolCalls: []llm.ToolCall{{Index: &i,
				Function: &llm.FunctionCall{Arguments: d.PartialJSON}}}}, nil), nil
		case "thinking_delta":
			var m llm.Message
			convert.SetReasoning(&m, d.Thinking, []convert.ReasoningDetail{{Type: convert.ReasoningText,
				Text: d.Thinking, Format: reasoningFormat, Index: st.index}})
			return s.chunk(&m, nil), nil
		case "signature_delta":
			var m llm.Message
			convert.SetReasoning(&m, "", []convert.ReasoningDetail{{Type: convert.ReasoningText,
				Signature: d.Signature, Format: reasoningFormat, Index: st.index}})
			return s.chunk(&m, nil), nil
		}
		return nil, nil // citations_delta and future kinds

	case "message_delta":
		var d delta
		json.Unmarshal(e.Delta, &d)
		if u := e.Usage; u != nil {
			s.usage.OutputTokens = u.OutputTokens
			// Recent API versions repeat the input counts here, final after server tools.
			if u.InputTokens > 0 {
				s.usage.InputTokens = u.InputTokens
				s.usage.CacheReadInputTokens = u.CacheReadInputTokens
				s.usage.CacheCreationInputTokens = u.CacheCreationInputTokens
			}
		}
		if d.StopReason == "" {
			return nil, nil
		}
		return s.chunk(&llm.Message{}, convert.Ptr(finishReason(d.StopReason))), nil

	case "message_stop":
		s.done = true
		return nil, nil

	case "error":
		e2 := &provider.UpstreamError{Provider: s.provider}
		fillError(e2, mustWrap(e.Error))
		if e2.Message == "" {
			e2.Message = "error event without a message"
		}
		return nil, e2
	}
	return nil, nil // ping, content_block_stop
}

// mustWrap puts an "error" value back under its key for fillError.
func mustWrap(raw json.RawMessage) []byte {
	return convert.Raw(map[string]json.RawMessage{"error": raw})
}

func (s *stream) chunk(delta *llm.Message, finish *string) *llm.ChatResponse {
	ch := &llm.ChatResponse{ID: s.id, Object: "chat.completion.chunk", Created: s.created, Model: s.model}
	if delta != nil {
		ch.Choices = []llm.Choice{{Index: 0, Delta: delta, FinishReason: finish}}
	}
	return ch
}

func (s *stream) Close() error {
	s.idle.Stop()
	s.cancel(nil)
	return s.body.Close()
}

// wrap reports why the stream stopped: the context's cause (client cancel, idle timeout)
// is more useful than the "use of closed connection" read error it produces.
func (s *stream) wrap(err error) error {
	if s.ctx.Err() != nil {
		err = context.Cause(s.ctx)
	}
	return fmt.Errorf("%s: %w", s.provider, err)
}
