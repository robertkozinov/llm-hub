package openai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

const streamReq = `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true}`

func textChunk(s string) string {
	return `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"content":"` + s + `"},"finish_reason":null}]}` + "\n\n"
}

const usageChunk = `data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":3,"completion_tokens":5,"total_tokens":8}}` + "\n\n"

const done = "data: [DONE]\n\n"

func sseUpstream(t *testing.T, body string) provider.Conn {
	t.Helper()
	return upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, body)
	})
}

func openStream(t *testing.T, ctx context.Context, conn provider.Conn) provider.Stream {
	t.Helper()
	s, err := New(http.DefaultClient).ChatStream(ctx, conn, mustRequest(t, streamReq))
	if err != nil {
		t.Fatalf("ChatStream: %v", err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// recvAll reads chunks until the first error and returns both.
func recvAll(s provider.Stream) ([]*llm.ChatResponse, error) {
	var chunks []*llm.ChatResponse
	for {
		c, err := s.Recv()
		if err != nil {
			return chunks, err
		}
		chunks = append(chunks, c)
	}
}

func setIdleTimeout(t *testing.T, d time.Duration) {
	old := idleTimeout
	idleTimeout = d
	t.Cleanup(func() { idleTimeout = old })
}

func TestStream_StreamOptions(t *testing.T) {
	tests := []struct {
		name          string
		clientOptions string // "" means the client sent none
		wantExtraKey  string
	}{
		{"client sent none", "", ""},
		{"client asked include_usage false", `{"include_usage":false}`, ""},
		{"client fields kept", `{"include_obfuscation":false}`, "include_obfuscation"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				body := readBody(t, r)
				if body["stream"] != true {
					t.Errorf("stream = %v, want true", body["stream"])
				}
				opts, _ := body["stream_options"].(map[string]any)
				if opts["include_usage"] != true {
					t.Errorf("stream_options = %v, want include_usage true", opts)
				}
				if tt.wantExtraKey != "" {
					if _, ok := opts[tt.wantExtraKey]; !ok {
						t.Errorf("client field %s lost: %v", tt.wantExtraKey, opts)
					}
				}
				io.WriteString(w, done)
			})

			in := `{"model":"m","messages":[],"stream":true}`
			if tt.clientOptions != "" {
				in = `{"model":"m","messages":[],"stream":true,"stream_options":` + tt.clientOptions + `}`
			}
			req := mustRequest(t, in)
			before, _ := json.Marshal(req)

			s, err := New(http.DefaultClient).ChatStream(context.Background(), conn, req)
			if err != nil {
				t.Fatal(err)
			}
			recvAll(s)
			s.Close()

			if after, _ := json.Marshal(req); string(before) != string(after) {
				t.Errorf("request changed\nbefore: %s\n after: %s", before, after)
			}
		})
	}
}

func TestStream_TextChunksThenDone(t *testing.T) {
	s := openStream(t, context.Background(), sseUpstream(t, textChunk("Hel")+textChunk("lo")+textChunk("!")+usageChunk+done))

	chunks, err := recvAll(s)
	if err != io.EOF {
		t.Fatalf("want io.EOF, got %v", err)
	}
	if len(chunks) != 4 {
		t.Fatalf("want 4 chunks, got %d", len(chunks))
	}
	var text strings.Builder
	for _, c := range chunks[:3] {
		text.WriteString(*c.Choices[0].Delta.Content.Text)
	}
	if text.String() != "Hello!" {
		t.Errorf("text = %q", text.String())
	}
	if u := chunks[3].Usage; u == nil || u.TotalTokens != 8 || len(chunks[3].Choices) != 0 {
		t.Errorf("usage chunk = %+v", chunks[3])
	}
}

func TestStream_NoUsage(t *testing.T) {
	s := openStream(t, context.Background(), sseUpstream(t, textChunk("a")+done))
	chunks, err := recvAll(s)
	if err != io.EOF || len(chunks) != 1 {
		t.Errorf("got %d chunks, err %v; want 1 and io.EOF", len(chunks), err)
	}
}

func TestStream_ToolCallFragments(t *testing.T) {
	frag := func(index int, extra string) string {
		return fmt.Sprintf(`data: {"id":"c1","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":{"tool_calls":[{"index":%d%s}]},"finish_reason":null}]}`+"\n\n", index, extra)
	}
	body := frag(0, `,"id":"call_a","type":"function","function":{"name":"get_weather","arguments":""}`) +
		frag(1, `,"id":"call_b","type":"function","function":{"name":"get_weather","arguments":""}`) +
		frag(0, `,"function":{"arguments":"{\"city\""}`) +
		frag(1, `,"function":{"arguments":"{\"city\""}`) +
		frag(1, `,"function":{"arguments":":\"Rome\"}"}`) +
		frag(0, `,"function":{"arguments":":\"Paris\"}"}`) +
		done
	s := openStream(t, context.Background(), sseUpstream(t, body))

	chunks, err := recvAll(s)
	if err != io.EOF {
		t.Fatalf("want io.EOF, got %v", err)
	}
	type call struct{ id, name, args string }
	calls := map[int]*call{}
	for _, c := range chunks {
		for _, tc := range c.Choices[0].Delta.ToolCalls {
			if tc.Index == nil {
				t.Fatal("tool call fragment without index")
			}
			cl := calls[*tc.Index]
			if cl == nil {
				cl = &call{}
				calls[*tc.Index] = cl
			}
			if tc.ID != "" {
				cl.id = tc.ID
			}
			if tc.Function != nil {
				if tc.Function.Name != "" {
					cl.name = tc.Function.Name
				}
				cl.args += tc.Function.Arguments
			}
		}
	}
	want := map[int]call{0: {"call_a", "get_weather", `{"city":"Paris"}`}, 1: {"call_b", "get_weather", `{"city":"Rome"}`}}
	for i, w := range want {
		if calls[i] == nil || *calls[i] != w {
			t.Errorf("call %d = %+v, want %+v", i, calls[i], w)
		}
	}
}

func TestStream_ErrorEventMidStream(t *testing.T) {
	s := openStream(t, context.Background(), sseUpstream(t,
		textChunk("a")+`data: {"error":{"message":"overloaded","type":"server_error"}}`+"\n\n"))

	chunks, err := recvAll(s)
	if len(chunks) != 1 {
		t.Fatalf("want 1 chunk before the error, got %d", len(chunks))
	}
	up := asUpstream(t, err)
	want := provider.UpstreamError{Provider: "openai", Status: 0, Message: "overloaded", Type: "server_error"}
	if *up != want {
		t.Errorf("got  %+v\nwant %+v", *up, want)
	}
}

func TestStream_Truncated(t *testing.T) {
	tests := []struct{ name, body string }{
		{"closed without [DONE]", textChunk("a")},
		{"closed mid-event", textChunk("a") + `data: {"id":"c1"`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := openStream(t, context.Background(), sseUpstream(t, tt.body))
			chunks, err := recvAll(s)
			if len(chunks) != 1 || !errors.Is(err, io.ErrUnexpectedEOF) {
				t.Errorf("got %d chunks, err %v; want 1 and io.ErrUnexpectedEOF", len(chunks), err)
			}
			if got := provider.MapError(err); got.HTTPStatus != http.StatusBadGateway {
				t.Errorf("MapError = %d, want 502", got.HTTPStatus)
			}
		})
	}
}

func TestStream_Non200BeforeStream(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Retry-After", "3")
		w.WriteHeader(429)
		io.WriteString(w, `{"error":{"message":"slow down"}}`)
	})
	_, err := New(http.DefaultClient).ChatStream(context.Background(), conn, mustRequest(t, streamReq))
	if up := asUpstream(t, err); up.Status != 429 || up.RetryAfter != "3" {
		t.Errorf("got %+v, want 429 with Retry-After 3", *up)
	}
}

// endlessUpstream sends a chunk every 10 ms until the request is cancelled,
// then closes the returned channel.
func endlessUpstream(t *testing.T) (provider.Conn, <-chan struct{}) {
	t.Helper()
	cancelled := make(chan struct{})
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body) // until the body is read, the server does not notice a closed connection
		w.Header().Set("Content-Type", "text/event-stream")
		for {
			select {
			case <-r.Context().Done():
				close(cancelled)
				return
			case <-time.After(10 * time.Millisecond):
				io.WriteString(w, textChunk("x"))
				w.(http.Flusher).Flush()
			}
		}
	})
	return conn, cancelled
}

func waitClosed(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(time.Second):
		t.Fatalf("%s: provider did not see the cancellation within 1s", what)
	}
}

func TestStream_ContextCancelStopsUpstream(t *testing.T) {
	conn, cancelled := endlessUpstream(t)
	ctx, cancel := context.WithCancel(context.Background())
	s := openStream(t, ctx, conn)

	if _, err := s.Recv(); err != nil {
		t.Fatal(err)
	}
	cancel()
	waitClosed(t, cancelled, "cancel")

	if _, err := s.Recv(); !errors.Is(err, context.Canceled) {
		t.Errorf("Recv after cancel: want context.Canceled, got %v", err)
	}
}

func TestStream_CloseStopsUpstream(t *testing.T) {
	conn, cancelled := endlessUpstream(t)
	s := openStream(t, context.Background(), conn)

	if _, err := s.Recv(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Errorf("Close: %v", err)
	}
	waitClosed(t, cancelled, "Close")
}

func TestStream_IdleTimeout(t *testing.T) {
	setIdleTimeout(t, 50*time.Millisecond)
	cancelled := make(chan struct{})
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, textChunk("a"))
		w.(http.Flusher).Flush()
		<-r.Context().Done() // then silence without closing the connection
		close(cancelled)
	})
	s := openStream(t, context.Background(), conn)

	if _, err := s.Recv(); err != nil {
		t.Fatal(err)
	}
	for i := range 2 { // the second call takes the "already cancelled" path
		_, err := s.Recv()
		if got := provider.MapError(err); got.HTTPStatus != http.StatusGatewayTimeout || got.Code != "provider_timeout" {
			t.Errorf("Recv %d: MapError = %d %s, want 504 provider_timeout (err: %v)", i, got.HTTPStatus, got.Code, err)
		}
	}
	waitClosed(t, cancelled, "idle timeout")
}

func TestStream_HeartbeatResetsIdleTimeout(t *testing.T) {
	setIdleTimeout(t, 50*time.Millisecond)
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		for range 8 { // 160 ms of heartbeats only, well past the 50 ms timeout
			io.WriteString(w, ": keep-alive\n\n")
			w.(http.Flusher).Flush()
			time.Sleep(20 * time.Millisecond)
		}
		io.WriteString(w, textChunk("a")+done)
	})
	s := openStream(t, context.Background(), conn)

	chunks, err := recvAll(s)
	if err != io.EOF || len(chunks) != 1 {
		t.Errorf("got %d chunks, err %v; want 1 and io.EOF", len(chunks), err)
	}
}
