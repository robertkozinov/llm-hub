package metered

import (
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

type fakeStream struct {
	chunks []string
	err    error // after the chunks
}

func (f *fakeStream) Recv() (*llm.ChatResponse, error) {
	if len(f.chunks) == 0 {
		return nil, f.err
	}
	var c llm.ChatResponse
	err := json.Unmarshal([]byte(f.chunks[0]), &c)
	f.chunks = f.chunks[1:]
	return &c, err
}

func (f *fakeStream) Close() error { return nil }

// partialStream is a stream whose adapter knows some usage before the end.
type partialStream struct {
	fakeStream
	usage *llm.Usage
	final bool
}

func (p *partialStream) PartialUsage() (*llm.Usage, bool) { return p.usage, p.final }

const (
	text       = `{"choices":[{"delta":{"content":"abcdefgh"}}]}` // 2 tokens
	finish     = `{"choices":[{"delta":{},"finish_reason":"stop"}]}`
	usageOnly  = `{"choices":[],"usage":{"prompt_tokens":50,"completion_tokens":9}}`
	running    = `{"choices":[{"delta":{"content":"abcdefgh"}}],"usage":{"prompt_tokens":50,"completion_tokens":3}}`
	withFinish = `{"choices":[{"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":50,"completion_tokens":9}}`
)

var errCut = errors.New("connection lost")

func TestUsage(t *testing.T) {
	request := `{"messages":[{"role":"user","content":"hi"}]}` // 5 tokens
	tests := []struct {
		name   string
		stream interface {
			Recv() (*llm.ChatResponse, error)
			Close() error
		}
		prompt, completion int
		estimated          bool
	}{
		{"normal end", &fakeStream{[]string{text, finish, usageOnly}, io.EOF}, 50, 9, false},
		{"normal end, no usage", &fakeStream{[]string{text, finish}, io.EOF}, -1, -1, false},
		{"cut after the final usage", &fakeStream{[]string{text, finish, usageOnly}, errCut}, 50, 9, false},
		{"cut after usage with finish_reason", &fakeStream{[]string{text, withFinish}, errCut}, 50, 9, false},
		{"cut, nothing known", &fakeStream{[]string{text, text}, errCut}, 5, 4, true},
		{"cut before the first chunk", &fakeStream{nil, errCut}, 5, 0, true},
		{"cut after a running total", &fakeStream{[]string{text, running, text}, errCut}, 50, 5, true},
		{"adapter knows nothing yet", &partialStream{fakeStream{[]string{text}, errCut}, nil, false}, 5, 2, true},
		{"adapter knows the prompt", &partialStream{fakeStream{[]string{text}, errCut}, &llm.Usage{PromptTokens: 50}, false}, 50, 2, true},
		{"adapter has a snapshot", &partialStream{fakeStream{[]string{text}, errCut}, &llm.Usage{PromptTokens: 50, CompletionTokens: 7}, false}, 50, 7, true},
		{"adapter has the final count", &partialStream{fakeStream{[]string{text}, errCut}, &llm.Usage{PromptTokens: 50, CompletionTokens: 7}, true}, 50, 7, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := New(tt.stream, parse(t, request))
			for {
				if _, err := s.Recv(); err != nil {
					break
				}
			}
			u, estimated := s.Usage()
			if estimated != tt.estimated {
				t.Errorf("estimated = %v, want %v", estimated, tt.estimated)
			}
			if u == nil {
				if tt.prompt >= 0 {
					t.Fatal("no usage")
				}
				return
			}
			if u.PromptTokens != tt.prompt || u.CompletionTokens != tt.completion {
				t.Errorf("tokens = %d/%d, want %d/%d", u.PromptTokens, u.CompletionTokens, tt.prompt, tt.completion)
			}
		})
	}
}

func parse(t *testing.T, body string) *llm.ChatRequest {
	t.Helper()
	var req llm.ChatRequest
	if err := json.Unmarshal([]byte(body), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

func TestAddText(t *testing.T) {
	tests := []struct {
		text string
		want int
	}{
		{"", 0},
		{"a", 1},
		{"abcdefgh", 2},
		{"приветприв", 4},
		{"你好世界", 4},
		{"🙂", 1},
	}
	for _, tt := range tests {
		var w weight
		w.addText(tt.text)
		if got := w.tokens(); got != tt.want {
			t.Errorf("%q = %d tokens, want %d", tt.text, got, tt.want)
		}
	}
}

func TestPromptTokens(t *testing.T) {
	image := "data:image/png;base64," + strings.Repeat("A", 100_000)
	tests := []struct {
		name, body string
		want       int
	}{
		{"image by a fixed size, not by its base64", `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"` + image + `"}}]}]}`, 4 + 765},
		{"low detail image", `{"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"` + image + `","detail":"low"}}]}]}`, 4 + 85},
		{"tools", `{"messages":[],"tools":[{"type":"function","function":{"name":"echo","description":"abcd","parameters":{"a":1}}}]}`, 4 + 1 + 1 + 2},
		{"tool calls in the history", `{"messages":[{"role":"assistant","content":null,"tool_calls":[{"id":"x","type":"function","function":{"name":"echo","arguments":"{\"a\":12}"}}]}]}`, 4 + 1 + 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := promptTokens(parse(t, tt.body)); got != tt.want {
				t.Errorf("tokens = %d, want %d", got, tt.want)
			}
		})
	}
}

func TestAddAnswer(t *testing.T) {
	tests := []struct {
		name, delta string
		want        int
	}{
		{"reasoning", `{"reasoning":"abcdefgh"}`, 2},
		{"reasoning under two names counts once", `{"reasoning":"abcdefgh","reasoning_content":"abcdefgh"}`, 2},
		{"tool call", `{"tool_calls":[{"index":0,"function":{"name":"echo","arguments":"{\"a\":12}"}}]}`, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var m llm.Message
			if err := json.Unmarshal([]byte(tt.delta), &m); err != nil {
				t.Fatal(err)
			}
			var w weight
			w.addAnswer(&m)
			if got := w.tokens(); got != tt.want {
				t.Errorf("tokens = %d, want %d", got, tt.want)
			}
		})
	}
}
