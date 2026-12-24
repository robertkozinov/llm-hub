// Package metered counts the tokens of a stream, also when it ends before the provider
// reports them (ADR 18). It keeps counts only, never the text of the answer.
package metered

import (
	"io"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

// Stream passes a provider's stream through and counts its tokens. Like the stream
// itself, it is not safe for concurrent use.
type Stream struct {
	provider.Stream
	req *llm.ChatRequest

	usage    *llm.Usage // the last usage the provider sent
	since    weight     // the answer received after it
	finished bool       // a finish_reason was seen
	final    bool       // usage covers the whole answer
	ended    bool       // the stream came to its normal end
}

// New wraps the provider's answer to req.
func New(s provider.Stream, req *llm.ChatRequest) *Stream {
	return &Stream{Stream: s, req: req}
}

func (s *Stream) Recv() (*llm.ChatResponse, error) {
	chunk, err := s.Stream.Recv()
	if err != nil {
		s.ended = s.ended || err == io.EOF
		return nil, err
	}
	for _, c := range chunk.Choices {
		if c.Delta != nil {
			s.since.addAnswer(c.Delta)
		}
		if c.FinishReason != nil {
			s.finished = true
		}
	}
	if chunk.Usage != nil {
		s.usage, s.since = chunk.Usage, 0
		// Some providers send a running total with every chunk; only the last one is final.
		s.final = s.finished || len(chunk.Choices) == 0
	}
	return chunk, nil
}

// Usage returns the tokens spent so far. estimated is true if the stream was interrupted
// and the counts are not the provider's final ones. A stream that ended normally without
// usage gives nil: that provider does not report it.
func (s *Stream) Usage() (u *llm.Usage, estimated bool) {
	if s.ended || s.final {
		return s.usage, false
	}
	known := s.usage
	if known == nil {
		if p, ok := s.Stream.(provider.PartialUsager); ok {
			var final bool
			if known, final = p.PartialUsage(); final {
				return known, false
			}
		}
	}

	var out llm.Usage
	if known != nil {
		out = *known // keeps the cached tokens, which cost less
	}
	if out.PromptTokens == 0 {
		out.PromptTokens = promptTokens(s.req)
	}
	// The adapter's partial count, if there is one, already covers the answer so far.
	if s.usage != nil || out.CompletionTokens == 0 {
		out.CompletionTokens += s.since.tokens()
	}
	out.TotalTokens = out.PromptTokens + out.CompletionTokens
	return &out, true
}
