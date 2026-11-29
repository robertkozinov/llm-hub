package openai

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

// If the provider sends no bytes at all for this long, the stream is cut.
// ResponseHeaderTimeout covers only the wait before the headers. A var so tests can lower it.
var idleTimeout = 2 * time.Minute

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
	resp, err := a.do(ctx, c, http.MethodPost, "/chat/completions", body)
	if err != nil {
		cancel(nil)
		return nil, err
	}

	s := &stream{
		provider: c.Code,
		ctx:      ctx,
		cancel:   cancel,
		body:     resp.Body,
	}
	idleErr := fmt.Errorf("no data from provider for %s: %w", idleTimeout, context.DeadlineExceeded)
	s.timer = time.AfterFunc(idleTimeout, func() { cancel(idleErr) })
	s.events = sse.NewReader(&idleResetReader{r: resp.Body, timer: s.timer, d: idleTimeout})
	return s, nil
}

type stream struct {
	provider string
	ctx      context.Context
	cancel   context.CancelCauseFunc
	body     io.ReadCloser
	timer    *time.Timer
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
	s.timer.Stop()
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

// idleResetReader restarts the idle timer on every byte from the provider,
// including SSE comments like ": keep-alive" that sse.Reader drops.
type idleResetReader struct {
	r     io.Reader
	timer *time.Timer
	d     time.Duration
}

func (ir *idleResetReader) Read(p []byte) (int, error) {
	n, err := ir.r.Read(p)
	if n > 0 {
		ir.timer.Reset(ir.d)
	}
	return n, err
}
