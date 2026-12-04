package openai

import (
	"bytes"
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
	body := *req
	body.Stream = true
	// Copy the client's options so its other fields (include_obfuscation, ...) reach the provider
	// and the caller's request stays unchanged. Usage is always requested; the server hides it if the client did not ask.
	var opts llm.StreamOptions
	if req.StreamOptions != nil {
		opts = *req.StreamOptions
	}
	opts.IncludeUsage = true
	body.StreamOptions = &opts

	ctx, cancel := context.WithCancelCause(ctx)
	resp, err := httpx.Do(ctx, cancel, a.client, c, request(c, http.MethodPost, "/chat/completions", body), readUpstreamError(c.Code))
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
	}, nil
}

type stream struct {
	provider string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	body     io.ReadCloser
	idle     *httpx.IdleReader
	events   *sse.Reader
}

func (s *stream) Recv() (*llm.ChatResponse, error) {
	for {
		// Data already buffered must not be handed out after a cancel or an idle timeout.
		if s.ctx.Err() != nil {
			return nil, s.wrap(s.ctx.Err())
		}
		ev, err := s.events.Next()
		if err == io.EOF {
			err = io.ErrUnexpectedEOF // the stream must end with [DONE]
		}
		if err != nil {
			return nil, s.wrap(err)
		}

		data := bytes.TrimSpace(ev.Data)
		switch {
		case len(data) == 0:
			continue
		case string(data) == "[DONE]":
			return nil, io.EOF
		}

		var chunk llm.ChatResponse
		if err := json.Unmarshal(data, &chunk); err != nil {
			return nil, fmt.Errorf("%s: decode stream chunk: %w", s.provider, err)
		}
		if raw, ok := chunk.Extra["error"]; ok && string(raw) != "null" {
			e := &provider.UpstreamError{Provider: s.provider, Status: 0}
			fillFromError(e, raw)
			if e.Message == "" {
				e.Message = "error event without a message"
			}
			return nil, e
		}
		return &chunk, nil
	}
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
