package gemini

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/httpx"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

func (a *Adapter) ChatStream(ctx context.Context, c provider.Conn, req *llm.ChatRequest) (provider.Stream, error) {
	body, err := buildRequest(c, req)
	if err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancelCause(ctx)
	r := request(c, http.MethodPost, modelPath(req.Model)+":streamGenerateContent?alt=sse", body)
	resp, err := httpx.Do(ctx, cancel, a.client, c, r, readError(c.Code))
	if err != nil {
		cancel(nil)
		return nil, err
	}
	idle := httpx.WatchIdle(resp.Body, c, cancel)
	return &stream{
		provider: c.Code,
		model:    req.Model,
		ctx:      ctx,
		cancel:   cancel,
		body:     resp.Body,
		idle:     idle,
		events:   sse.NewReader(idle, 0),
		created:  a.created(),
		conv:     &converter{newID: a.id},
	}, nil
}

// stream: every Gemini event is a whole GenerateContentResponse with the next piece of
// each candidate; usage in the last one is the total. The stream ends with the body:
// Gemini sends no [DONE], so a cut stream is told apart by a missing finishReason.
type stream struct {
	provider string
	model    string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	body     io.ReadCloser
	idle     *httpx.IdleReader
	events   *sse.Reader

	created  int64
	conv     *converter
	id       string
	started  bool
	finished bool // a finishReason was seen
	last     response
	done     bool
}

func (s *stream) Recv() (*llm.ChatResponse, error) {
	for {
		if s.done {
			return nil, io.EOF
		}
		if s.ctx.Err() != nil {
			return nil, s.wrap(s.ctx.Err())
		}
		ev, err := s.events.Next()
		if err == io.EOF {
			if !s.finished {
				return nil, s.wrap(io.ErrUnexpectedEOF)
			}
			s.done = true
			ch := s.chunk()
			ch.Choices = []llm.Choice{}
			ch.Usage = usage(s.last)
			if ch.Usage == nil {
				return nil, io.EOF
			}
			return ch, nil
		}
		if err != nil {
			return nil, s.wrap(err)
		}
		data := bytes.TrimSpace(ev.Data)
		if len(data) == 0 {
			continue
		}
		var probe struct {
			Error json.RawMessage `json:"error"`
		}
		if json.Unmarshal(data, &probe) == nil && len(probe.Error) > 0 {
			e := &provider.UpstreamError{Provider: s.provider}
			fillError(e, data)
			if e.Message == "" {
				e.Message = "error event without a message"
			}
			return nil, e
		}
		var r response
		if err := json.Unmarshal(data, &r); err != nil {
			return nil, fmt.Errorf("%s: decode stream chunk: %w", s.provider, err)
		}
		if r.UsageMetadata != nil {
			s.last = r
		}
		ch := s.conv.response(r, s.created, s.model, true)
		s.id = cmp.Or(s.id, ch.ID)
		ch.ID = s.id
		for _, c := range ch.Choices {
			if c.FinishReason != nil {
				s.finished = true
			}
		}
		if !s.started {
			s.started = true
			for i := range ch.Choices {
				ch.Choices[i].Delta.Role = "assistant"
			}
		}
		if len(ch.Choices) == 0 {
			continue // usage only: it comes once the stream ends
		}
		return ch, nil
	}
}

func (s *stream) chunk() *llm.ChatResponse {
	return &llm.ChatResponse{ID: s.id, Object: "chat.completion.chunk", Created: s.created,
		Model: cmp.Or(s.last.ModelVersion, s.model)}
}

// PartialUsage: Gemini repeats the running total in its events.
func (s *stream) PartialUsage() (u *llm.Usage, final bool) {
	u = usage(s.last)
	return u, u != nil && s.finished
}

func (s *stream) Close() error {
	s.idle.Stop()
	s.cancel(nil)
	return s.body.Close()
}

func (s *stream) wrap(err error) error {
	if s.ctx.Err() != nil {
		err = context.Cause(s.ctx)
	}
	return fmt.Errorf("%s: %w", s.provider, err)
}
