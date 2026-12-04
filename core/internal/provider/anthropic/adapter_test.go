package anthropic

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/providertest"
)

func newAdapter() *Adapter {
	a := New(http.DefaultClient)
	a.now = func() time.Time { return time.Unix(1700000000, 0) }
	return a
}

func conn(url string) provider.Conn {
	return provider.Conn{Code: "anthropic", BaseURL: url, APIKey: "sk-ant-test", API: provider.APIAnthropic, ModelMaxOutput: 64000}
}

func readRequest(t *testing.T, path string) *llm.ChatRequest {
	t.Helper()
	var req llm.ChatRequest
	if err := json.Unmarshal(providertest.Read(t, path), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

// Each case in testdata has in.json (the client's OpenAI request) and upstream.json
// (Anthropic's answer, written from the API docs). The golden files are what the adapter
// sent to Anthropic and what it gave back.
func TestChat_Golden(t *testing.T) {
	for _, name := range []string{"text", "tools", "history", "server_tools"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			up := providertest.NewUpstream(t, 200, "application/json", providertest.Read(t, filepath.Join(dir, "upstream.json")))
			resp, err := newAdapter().Chat(context.Background(), conn(up.URL), readRequest(t, filepath.Join(dir, "in.json")))
			if err != nil {
				t.Fatal(err)
			}
			r, body := up.Last(t)
			if r.URL.Path != "/messages" || r.Header.Get("x-api-key") != "sk-ant-test" || r.Header.Get("anthropic-version") != apiVersion {
				t.Errorf("request %s %s, x-api-key %q, anthropic-version %q", r.Method, r.URL.Path,
					r.Header.Get("x-api-key"), r.Header.Get("anthropic-version"))
			}
			providertest.Golden(t, filepath.Join(dir, "want_request.json"), providertest.RawJSON(t, body))
			providertest.Golden(t, filepath.Join(dir, "want_response.json"), resp)
		})
	}
}

func TestChatStream_Golden(t *testing.T) {
	for _, name := range []string{"stream_text", "stream_tools", "stream_server_tools"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			up := providertest.NewUpstream(t, 200, "text/event-stream", providertest.Read(t, filepath.Join(dir, "upstream.sse")))
			s, err := newAdapter().ChatStream(context.Background(), conn(up.URL), readRequest(t, filepath.Join(dir, "in.json")))
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			var chunks []*llm.ChatResponse
			for {
				ch, err := s.Recv()
				if err == io.EOF {
					break
				}
				if err != nil {
					t.Fatal(err)
				}
				chunks = append(chunks, ch)
			}
			_, body := up.Last(t)
			providertest.Golden(t, filepath.Join(dir, "want_request.json"), providertest.RawJSON(t, body))
			providertest.Golden(t, filepath.Join(dir, "want_chunks.json"), chunks)
		})
	}
}

func TestChatStream_Broken(t *testing.T) {
	start := `event: message_start
data: {"type":"message_start","message":{"id":"m","model":"x","usage":{"input_tokens":1}}}

`
	tests := []struct {
		name    string
		sse     string
		wantErr func(error) bool
	}{
		{"error event", start + `event: error
data: {"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}

`, func(err error) bool {
			var up *provider.UpstreamError
			return errors.As(err, &up) && up.Status == 0 && up.Message == "Overloaded" && up.Type == "overloaded_error"
		}},
		{"cut before message_stop", start, func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := providertest.NewUpstream(t, 200, "text/event-stream", []byte(tt.sse))
			s, err := newAdapter().ChatStream(context.Background(), conn(up.URL), &llm.ChatRequest{Model: "x"})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.Recv(); err != nil { // the role chunk
				t.Fatal(err)
			}
			_, err = s.Recv()
			if !tt.wantErr(err) {
				t.Errorf("got %v", err)
			}
			if got := provider.MapError(err); got.HTTPStatus != http.StatusBadGateway {
				t.Errorf("mapped to %d, want 502", got.HTTPStatus)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		status     int
		body       string
		wantStatus int
		wantCode   string
		wantMsg    string
	}{
		{400, `{"type":"error","error":{"type":"invalid_request_error","message":"max_tokens: too big"}}`, 400, "", "anthropic: max_tokens: too big"},
		{401, `{"type":"error","error":{"type":"authentication_error","message":"invalid x-api-key"}}`, 502, "provider_auth_failed", ""},
		{404, `{"type":"error","error":{"type":"not_found_error","message":"model: nope"}}`, 404, "", ""},
		{429, `{"type":"error","error":{"type":"rate_limit_error","message":"slow down"}}`, 429, "rate_limit_exceeded", ""},
		{529, `{"type":"error","error":{"type":"overloaded_error","message":"Overloaded"}}`, 502, "provider_error", ""},
		{500, `<html>oops</html>`, 502, "provider_error", "anthropic: <html>oops</html>"},
	}
	for _, tt := range tests {
		t.Run(http.StatusText(tt.status), func(t *testing.T) {
			up := providertest.NewUpstream(t, tt.status, "application/json", []byte(tt.body))
			up.SetHeader("Retry-After", "7")
			_, err := newAdapter().Chat(context.Background(), conn(up.URL), &llm.ChatRequest{Model: "x"})
			got := provider.MapError(err)
			if got.HTTPStatus != tt.wantStatus || got.Code != tt.wantCode {
				t.Errorf("got %d %q, want %d %q (%v)", got.HTTPStatus, got.Code, tt.wantStatus, tt.wantCode, err)
			}
			if tt.wantMsg != "" && got.Message != tt.wantMsg {
				t.Errorf("message = %q, want %q", got.Message, tt.wantMsg)
			}
			if tt.status == 429 && got.RetryAfter != "7" {
				t.Errorf("Retry-After = %q, want 7", got.RetryAfter)
			}
		})
	}
}

func TestUnsupportedParameters(t *testing.T) {
	tests := []struct {
		extra string
		param string // empty: accepted
	}{
		{`"n":2`, "n"},
		{`"n":1`, ""},
		{`"seed":7`, "seed"},
		{`"logit_bias":{"50256":-100}`, "logit_bias"},
		{`"logit_bias":{}`, ""},
		{`"presence_penalty":0.5`, "presence_penalty"},
		{`"presence_penalty":0`, ""},
		{`"frequency_penalty":1`, "frequency_penalty"},
		{`"logprobs":true`, "logprobs"},
		{`"logprobs":false`, ""},
		{`"top_logprobs":3`, "top_logprobs"},
		{`"modalities":["text","audio"]`, "modalities"},
		{`"modalities":["text"]`, ""},
		{`"response_format":{"type":"json_object"}`, "response_format"},
		{`"response_format":{"type":"text"}`, ""},
		{`"thinking":{"type":"adaptive"}`, ""}, // Anthropic's own field: passed as is
	}
	for _, tt := range tests {
		t.Run(tt.extra, func(t *testing.T) {
			up := providertest.NewUpstream(t, 200, "application/json", providertest.Read(t, "testdata/text/upstream.json"))
			req := readRequestString(t, `{"model":"x","messages":[{"role":"user","content":"hi"}],`+tt.extra+`}`)
			_, err := newAdapter().Chat(context.Background(), conn(up.URL), req)
			if tt.param == "" {
				if err != nil {
					t.Fatalf("rejected: %v", err)
				}
				return
			}
			got := provider.MapError(err)
			if got.HTTPStatus != 400 || got.Code != "unsupported_parameter" || got.Param != tt.param {
				t.Errorf("got %d %q param %q, want 400 unsupported_parameter %q", got.HTTPStatus, got.Code, got.Param, tt.param)
			}
			if up.Count() != 0 {
				t.Error("the request reached the provider")
			}
		})
	}
}

func readRequestString(t *testing.T, s string) *llm.ChatRequest {
	t.Helper()
	var req llm.ChatRequest
	if err := json.Unmarshal([]byte(s), &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

func TestMaxTokens(t *testing.T) {
	tests := []struct {
		name      string
		extra     string
		maxOutput int
		want      float64
	}{
		{"from the client", `,"max_tokens":50`, 64000, 50},
		{"max_completion_tokens wins", `,"max_tokens":50,"max_completion_tokens":70`, 64000, 70},
		{"from the catalog", ``, 64000, 64000},
		{"default", ``, 0, 4096},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := providertest.NewUpstream(t, 200, "application/json", providertest.Read(t, "testdata/text/upstream.json"))
			c := conn(up.URL)
			c.ModelMaxOutput = tt.maxOutput
			req := readRequestString(t, `{"model":"x","messages":[]`+tt.extra+`}`)
			if _, err := newAdapter().Chat(context.Background(), c, req); err != nil {
				t.Fatal(err)
			}
			_, body := up.Last(t)
			var sent map[string]any
			json.Unmarshal(body, &sent)
			if sent["max_tokens"] != tt.want {
				t.Errorf("max_tokens = %v, want %v", sent["max_tokens"], tt.want)
			}
		})
	}
}

func TestListModels_Pages(t *testing.T) {
	calls := 0
	srv := providertest.NewHandler(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.URL.Path != "/models" || r.Header.Get("x-api-key") != "sk-ant-test" {
			t.Errorf("got %s %s", r.URL.Path, r.Header.Get("x-api-key"))
		}
		if r.URL.Query().Get("after_id") == "" {
			io.WriteString(w, `{"data":[{"id":"claude-a","created_at":"2025-01-01T00:00:00Z","type":"model"}],"has_more":true,"last_id":"claude-a"}`)
			return
		}
		io.WriteString(w, `{"data":[{"id":"claude-b","created_at":"2025-02-01T00:00:00Z","type":"model"}],"has_more":false,"last_id":"claude-b"}`)
	})
	models, err := newAdapter().ListModels(context.Background(), conn(srv))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "claude-a,claude-b" || calls != 2 {
		t.Errorf("ids = %v after %d calls", ids, calls)
	}
}
