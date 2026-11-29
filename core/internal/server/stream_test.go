package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/sse"
)

const streamBody = `{"model":"fake/m1","stream":true,"messages":[{"role":"user","content":"hi"}]}`

func chunk(index int, content string) string {
	return fmt.Sprintf(`{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o",`+
		`"choices":[{"index":%d,"delta":{"content":%q},"finish_reason":null}]}`, index, content)
}

const usageChunk = `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o","choices":[],` +
	`"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`

// prefixed is a provider chunk as the client must see it.
func prefixed(chunk string) string {
	return strings.Replace(chunk, `"model":"gpt-4o"`, `"model":"fake/gpt-4o"`, 1)
}

// sseUpstream is a fake provider that sends the events, then [DONE] unless done is false.
func sseUpstream(done bool, events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		for _, e := range events {
			io.WriteString(w, "data: "+e+"\n\n")
			w.(http.Flusher).Flush()
		}
		if done {
			io.WriteString(w, "data: [DONE]\n\n")
		}
	}
}

// readEvents returns the data of every event in a complete client stream.
func readEvents(t *testing.T, raw []byte) []string {
	t.Helper()
	r := sse.NewReader(strings.NewReader(string(raw)))
	var out []string
	for {
		ev, err := r.Next()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatalf("broken stream: %v\n%s", err, raw)
		}
		out = append(out, string(ev.Data))
	}
}

// wantEvents compares events as JSON; "[DONE]" is compared as text.
func wantEvents(t *testing.T, raw []byte, want ...string) {
	t.Helper()
	got := readEvents(t, raw)
	if len(got) != len(want) {
		t.Fatalf("got %d events, want %d:\n%s", len(got), len(want), raw)
	}
	for i := range want {
		if want[i] == "[DONE]" || got[i] == "[DONE]" {
			if got[i] != want[i] {
				t.Errorf("event %d = %s, want %s", i, got[i], want[i])
			}
			continue
		}
		jsonEqual(t, []byte(want[i]), []byte(got[i]))
	}
}

func TestStream_PassesChunksAndDone(t *testing.T) {
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model         string          `json:"model"`
			Stream        bool            `json:"stream"`
			StreamOptions json.RawMessage `json:"stream_options"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		if body.Model != "m1" || !body.Stream {
			t.Errorf("provider got model %q, stream %v", body.Model, body.Stream)
		}
		sseUpstream(true, chunk(0, "he"), chunk(0, "llo"))(w, r)
	}))

	resp, raw := gw.call(t, "POST", "/v1/chat/completions", streamBody)
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status = %d, Content-Type = %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	wantEvents(t, raw, prefixed(chunk(0, "he")), prefixed(chunk(0, "llo")), "[DONE]")
}

func TestStream_UsageHiddenUnlessAsked(t *testing.T) {
	// Some providers put usage into the last chunk with choices instead of a separate one.
	final := `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"gpt-4o",` +
		`"choices":[{"index":0,"delta":{},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}`
	finalNoUsage := `{"id":"c1","object":"chat.completion.chunk","created":1,"model":"fake/gpt-4o",` +
		`"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`
	gw := newGateway(t, sseUpstream(true, chunk(0, "hi"), final, usageChunk))

	tests := []struct {
		name    string
		options string
		want    []string
	}{
		{"not asked", ``, []string{prefixed(chunk(0, "hi")), finalNoUsage, "[DONE]"}},
		{"asked false", `,"stream_options":{"include_usage":false}`, []string{prefixed(chunk(0, "hi")), finalNoUsage, "[DONE]"}},
		{"asked", `,"stream_options":{"include_usage":true}`, []string{prefixed(chunk(0, "hi")), prefixed(final), prefixed(usageChunk), "[DONE]"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			body := `{"model":"fake/m1","stream":true` + tt.options + `,"messages":[]}`
			_, raw := gw.call(t, "POST", "/v1/chat/completions", body)
			wantEvents(t, raw, tt.want...)
		})
	}
}

func TestStream_ErrorBeforeStartIsJSON(t *testing.T) {
	gw := newGateway(t, replyJSON(429, `{"error":{"message":"slow down"}}`))
	resp, body := gw.call(t, "POST", "/v1/chat/completions", streamBody)
	wantError(t, resp, body, http.StatusTooManyRequests, "rate_limit_exceeded")
}

func TestStream_ErrorMidStream(t *testing.T) {
	gw := newGateway(t, sseUpstream(false, chunk(0, "he"), chunk(0, "llo")))

	_, raw := gw.call(t, "POST", "/v1/chat/completions", streamBody)
	events := readEvents(t, raw)
	if len(events) != 3 {
		t.Fatalf("got %d events, want 2 chunks and an error:\n%s", len(events), raw)
	}
	var e apiError
	if err := json.Unmarshal([]byte(events[2]), &e); err != nil || e.Error.Message == "" {
		t.Fatalf("last event is not an error: %s", events[2])
	}
	if e.Error.Type != "api_error" || e.Error.Code != "provider_unavailable" {
		t.Errorf("error = %+v, want api_error/provider_unavailable", e.Error)
	}
}

func TestStream_ClientDisconnectCancelsUpstream(t *testing.T) {
	canceled := make(chan struct{})
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "data: "+chunk(0, "he")+"\n\n")
		w.(http.Flusher).Flush()
		select {
		case <-r.Context().Done():
			close(canceled)
		case <-time.After(5 * time.Second):
		}
	}))

	ctx, cancel := context.WithCancel(t.Context())
	req, _ := http.NewRequestWithContext(ctx, "POST", gw.url+"/v1/chat/completions", strings.NewReader(streamBody))
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if _, err := sse.NewReader(resp.Body).Next(); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	cancel()

	select {
	case <-canceled:
	case <-time.After(time.Second):
		t.Fatal("provider request was not canceled within 1s after the client left")
	}
}

func TestStream_Parallel(t *testing.T) {
	// The provider answers each request with chunks carrying that request's own text.
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Messages []struct {
				Content string `json:"content"`
			} `json:"messages"`
		}
		json.NewDecoder(r.Body).Decode(&body)
		id := body.Messages[0].Content
		sseUpstream(true, chunk(0, id+"-1"), chunk(0, id+"-2"), chunk(0, id+"-3"))(w, r)
	}))

	t.Run("group", func(t *testing.T) {
		for i := range 20 {
			t.Run(fmt.Sprint(i), func(t *testing.T) {
				t.Parallel()
				id := fmt.Sprintf("req%d", i)
				body := `{"model":"fake/m1","stream":true,"messages":[{"role":"user","content":"` + id + `"}]}`
				_, raw := gw.call(t, "POST", "/v1/chat/completions", body)
				wantEvents(t, raw, prefixed(chunk(0, id+"-1")), prefixed(chunk(0, id+"-2")), prefixed(chunk(0, id+"-3")), "[DONE]")
			})
		}
	})
}

func TestStream_MultipleChoicesInterleaved(t *testing.T) {
	chunks := []string{chunk(0, "a"), chunk(1, "x"), chunk(1, "y"), chunk(0, "b")}
	gw := newGateway(t, sseUpstream(true, append(chunks, usageChunk)...))

	_, raw := gw.call(t, "POST", "/v1/chat/completions", `{"model":"fake/m1","stream":true,"n":2,"messages":[]}`)
	var want []string
	for _, c := range chunks {
		want = append(want, prefixed(c))
	}
	wantEvents(t, raw, append(want, "[DONE]")...)
}

func TestStream_KeepAliveToClient(t *testing.T) {
	old := keepAliveInterval
	keepAliveInterval = 50 * time.Millisecond
	t.Cleanup(func() { keepAliveInterval = old })

	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "text/event-stream")
		w.(http.Flusher).Flush()
		time.Sleep(150 * time.Millisecond) // the model is thinking
		sseUpstream(true, chunk(0, "hi"))(w, r)
	}))

	_, raw := gw.call(t, "POST", "/v1/chat/completions", streamBody)
	first, _, _ := strings.Cut(string(raw), "data:")
	if !strings.Contains(first, ": keep-alive\n\n") {
		t.Errorf("no keep-alive before the first chunk:\n%s", raw)
	}
	wantEvents(t, raw, prefixed(chunk(0, "hi")), "[DONE]")
}
