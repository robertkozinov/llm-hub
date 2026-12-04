package openai

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/httpx"
)

const okResponse = `{"id":"c1","object":"chat.completion","created":1,"model":"gpt-4o",
	"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
	"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12}}`

func upstream(t *testing.T, h http.HandlerFunc) provider.Conn {
	t.Helper()
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return provider.Conn{Code: "openai", BaseURL: srv.URL, APIKey: "k"}
}

func mustRequest(t *testing.T, s string) *llm.ChatRequest {
	t.Helper()
	var req llm.ChatRequest
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

// chat sends a minimal request with the default client.
func chat(t *testing.T, conn provider.Conn) (*llm.ChatResponse, error) {
	t.Helper()
	return New(http.DefaultClient).Chat(context.Background(), conn, mustRequest(t, `{"model":"m","messages":[]}`))
}

func asUpstream(t *testing.T, err error) *provider.UpstreamError {
	t.Helper()
	var up *provider.UpstreamError
	if !errors.As(err, &up) {
		t.Fatalf("want *UpstreamError, got %T %v", err, err)
	}
	return up
}

func readBody(t *testing.T, r *http.Request) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.NewDecoder(r.Body).Decode(&m); err != nil {
		t.Errorf("provider got invalid JSON: %v", err)
	}
	return m
}

func TestChat_SendsRequestAndParsesResponse(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/chat/completions" {
			t.Errorf("got %s %s, want POST /chat/completions", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("Authorization = %q", got)
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q", got)
		}
		body := readBody(t, r)
		if body["model"] != "gpt-4o" || body["user"] != "u1" {
			t.Errorf("body = %v, want model gpt-4o and unknown field user", body)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, okResponse)
	})

	resp, err := New(http.DefaultClient).Chat(context.Background(), conn,
		mustRequest(t, `{"model":"gpt-4o","messages":[{"role":"user","content":"hi"}],"user":"u1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := resp.Choices[0].Message.Content.Text; got == nil || *got != "hello" {
		t.Errorf("content = %v, want hello", got)
	}
	if resp.Usage == nil || resp.Usage.TotalTokens != 12 {
		t.Errorf("usage = %+v, want total 12", resp.Usage)
	}
}

func TestChat_NoAuthHeaderWithoutKey(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if _, ok := r.Header["Authorization"]; ok {
			t.Errorf("Authorization must be absent, got %q", r.Header.Get("Authorization"))
		}
		io.WriteString(w, okResponse)
	})
	conn.APIKey = ""
	if _, err := chat(t, conn); err != nil {
		t.Fatal(err)
	}
}

func TestChat_DoesNotMutateRequest(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, okResponse) })
	req := mustRequest(t, `{"model":"m","messages":[{"role":"user","content":"hi"}],"stream":true,"stream_options":{"include_usage":true},"user":"u1"}`)
	before, _ := json.Marshal(req)

	if _, err := New(http.DefaultClient).Chat(context.Background(), conn, req); err != nil {
		t.Fatal(err)
	}
	after, _ := json.Marshal(req)
	if string(before) != string(after) {
		t.Errorf("request changed\nbefore: %s\n after: %s", before, after)
	}
}

func TestChat_StreamOptionsPassedAsIs(t *testing.T) {
	tests := []struct {
		name        string
		req         string
		wantOptions bool
	}{
		{"none added", `{"model":"m","messages":[]}`, false},
		{"client's own kept", `{"model":"m","messages":[],"stream_options":{"include_usage":true}}`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				body := readBody(t, r)
				if _, ok := body["stream_options"]; ok != tt.wantOptions {
					t.Errorf("stream_options present = %v, want %v (body %v)", ok, tt.wantOptions, body)
				}
				if body["stream"] == true {
					t.Error("non-stream request must not have stream:true")
				}
				io.WriteString(w, okResponse)
			})
			if _, err := New(http.DefaultClient).Chat(context.Background(), conn, mustRequest(t, tt.req)); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestChat_UpstreamErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		header     map[string]string
		body       string
		want       provider.UpstreamError
		msgContain string
	}{
		{
			name:   "OpenAI JSON error",
			status: 401,
			body:   `{"error":{"message":"bad key","type":"invalid_request_error","code":"invalid_api_key"}}`,
			want:   provider.UpstreamError{Status: 401, Message: "bad key", Type: "invalid_request_error", Code: "invalid_api_key"},
		},
		{
			name:   "Ollama string error",
			status: 404,
			body:   `{"error":"model \"x\" not found"}`,
			want:   provider.UpstreamError{Status: 404, Message: `model "x" not found`},
		},
		{
			name:   "numeric code",
			status: 400,
			body:   `{"error":{"message":"m","code":400}}`,
			want:   provider.UpstreamError{Status: 400, Message: "m", Code: "400"},
		},
		{
			name:       "non-JSON body",
			status:     502,
			body:       "<html>Bad Gateway</html>",
			want:       provider.UpstreamError{Status: 502},
			msgContain: "Bad Gateway",
		},
		{
			name:   "empty body",
			status: 500,
			want:   provider.UpstreamError{Status: 500, Message: "Internal Server Error"},
		},
		{
			name:   "Retry-After copied",
			status: 429,
			header: map[string]string{"Retry-After": "3"},
			body:   `{"error":{"message":"slow down"}}`,
			want:   provider.UpstreamError{Status: 429, Message: "slow down", RetryAfter: "3"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				for k, v := range tt.header {
					w.Header().Set(k, v)
				}
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			})
			_, err := chat(t, conn)

			up := asUpstream(t, err)
			want := tt.want
			want.Provider = "openai"
			if tt.msgContain != "" {
				if !strings.Contains(up.Message, tt.msgContain) {
					t.Errorf("Message %q does not contain %q", up.Message, tt.msgContain)
				}
				want.Message = up.Message
			}
			if *up != want {
				t.Errorf("got  %+v\nwant %+v", *up, want)
			}
		})
	}
}

func TestChat_LongNonJSONErrorIsCut(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(502)
		io.WriteString(w, strings.Repeat("я", 1000)) // 2000 bytes of 2-byte runes
	})
	_, err := chat(t, conn)
	up := asUpstream(t, err)
	if len(up.Message) > httpx.MaxErrorText || !utf8.ValidString(up.Message) {
		t.Errorf("message must be cut to %d bytes of valid UTF-8, got %d bytes", httpx.MaxErrorText, len(up.Message))
	}
}

func TestChat_InvalidResponseJSON(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "not json") })
	_, err := chat(t, conn)
	if err == nil {
		t.Fatal("want error")
	}
	if got := provider.MapError(err); got.HTTPStatus != http.StatusBadGateway {
		t.Errorf("MapError status = %d, want 502", got.HTTPStatus)
	}
}

func TestChat_ResponseTooLarge(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, okResponse) })
	a := New(http.DefaultClient)
	a.MaxResponseBytes = 100
	_, err := a.Chat(context.Background(), conn, mustRequest(t, `{"model":"m","messages":[]}`))
	if err == nil || !strings.Contains(err.Error(), "larger than") {
		t.Errorf("want too-large error, got %v", err)
	}
}

// The wait for the headers is per provider (Conn.FirstByteTimeout), not one value
// on the shared transport: Ollama loading a model needs more than a cloud provider.
func TestFirstByteTimeout(t *testing.T) {
	tests := []struct {
		name string
		call func(provider.Conn) error
	}{
		{"chat", func(c provider.Conn) error { _, err := chat(t, c); return err }},
		{"stream", func(c provider.Conn) error {
			s, err := New(http.DefaultClient).ChatStream(context.Background(), c, mustRequest(t, streamReq))
			if err == nil {
				s.Close()
			}
			return err
		}},
		{"list models", func(c provider.Conn) error {
			_, err := New(http.DefaultClient).ListModels(context.Background(), c)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cancelled := make(chan struct{})
			conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body) // until the body is read, the server does not notice a closed connection
				<-r.Context().Done()
				close(cancelled)
			})
			conn.FirstByteTimeout = 50 * time.Millisecond

			done := make(chan error, 1)
			go func() { done <- tt.call(conn) }()
			select {
			case err := <-done:
				if got := provider.MapError(err); got.HTTPStatus != http.StatusGatewayTimeout || got.Code != "provider_timeout" {
					t.Errorf("MapError = %d %s, want 504 provider_timeout (err: %v)", got.HTTPStatus, got.Code, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("request still waits after the first byte timeout")
			}
			waitClosed(t, cancelled, "first byte timeout")
		})
	}
}

// Once the headers are in, the first byte timer must not cut the body.
func TestFirstByteTimeout_StopsAfterHeaders(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		time.Sleep(100 * time.Millisecond)
		io.WriteString(w, okResponse)
	})
	conn.FirstByteTimeout = 50 * time.Millisecond
	if _, err := chat(t, conn); err != nil {
		t.Errorf("body after the headers was cut: %v", err)
	}
}

func TestChat_ContextCanceled(t *testing.T) {
	started := make(chan struct{})
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		close(started)
		<-r.Context().Done()
	})
	ctx, cancel := context.WithCancel(context.Background())
	go func() { <-started; cancel() }()

	_, err := New(http.DefaultClient).Chat(ctx, conn, mustRequest(t, `{"model":"m","messages":[]}`))
	if !errors.Is(err, context.Canceled) {
		t.Errorf("want context.Canceled, got %v", err)
	}
}

func TestListModels(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" {
			t.Errorf("got %s %s, want GET /models", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer k" {
			t.Errorf("Authorization = %q", got)
		}
		io.WriteString(w, `{"object":"list","data":[
			{"id":"gpt-4o","object":"model","created":1,"owned_by":"openai"},
			{"id":"o3","object":"model","created":2,"owned_by":"openai"}]}`)
	})
	models, err := New(http.DefaultClient).ListModels(context.Background(), conn)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "gpt-4o" || models[1].ID != "o3" {
		t.Errorf("models = %+v", models)
	}
}

func TestListModels_UpstreamError(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"bad key"}}`)
	})
	_, err := New(http.DefaultClient).ListModels(context.Background(), conn)
	if up := asUpstream(t, err); up.Status != 401 {
		t.Errorf("Status = %d, want 401", up.Status)
	}
}

// FirstByteTimeout covers only the wait for headers: a provider that sends them
// and then goes silent must not hang a plain request forever.
func TestPlainRequests_IdleTimeout(t *testing.T) {
	tests := []struct {
		name string
		call func(provider.Conn) error
	}{
		{"chat", func(c provider.Conn) error { _, err := chat(t, c); return err }},
		{"list models", func(c provider.Conn) error {
			_, err := New(http.DefaultClient).ListModels(context.Background(), c)
			return err
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cancelled := make(chan struct{})
			conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
				io.Copy(io.Discard, r.Body)
				w.Header().Set("Content-Type", "application/json")
				io.WriteString(w, `{"id":"c1",`)
				w.(http.Flusher).Flush()
				<-r.Context().Done()
				close(cancelled)
			})
			conn.IdleTimeout = 50 * time.Millisecond

			done := make(chan error, 1)
			go func() { done <- tt.call(conn) }()
			select {
			case err := <-done:
				if got := provider.MapError(err); got.HTTPStatus != http.StatusGatewayTimeout || got.Code != "provider_timeout" {
					t.Errorf("MapError = %d %s, want 504 provider_timeout (err: %v)", got.HTTPStatus, got.Code, err)
				}
			case <-time.After(2 * time.Second):
				t.Fatal("request still hangs after the idle timeout")
			}
			waitClosed(t, cancelled, "idle timeout")
		})
	}
}

// A slow but steady body must not be cut: every byte resets the idle timer.
func TestChat_SlowBodyIsNotCut(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		w.Header().Set("Content-Type", "application/json")
		body := `{"id":"c1","object":"chat.completion","created":1,"model":"m","choices":[]}`
		// ~375 ms in total, well past the timeout; 5 ms between bytes, far below it,
		// so that a scheduler stall under -race does not look like silence.
		for i := range body {
			io.WriteString(w, body[i:i+1])
			w.(http.Flusher).Flush()
			time.Sleep(5 * time.Millisecond)
		}
	})
	conn.IdleTimeout = 100 * time.Millisecond
	if _, err := chat(t, conn); err != nil {
		t.Errorf("slow body was cut: %v", err)
	}
}
