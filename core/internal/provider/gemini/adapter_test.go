package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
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
	n := 0
	a.newID = func() string { n++; return fmt.Sprintf("id%d", n) }
	return a
}

func conn(url string) provider.Conn {
	return provider.Conn{Code: "google", BaseURL: url, APIKey: "AIza-test", API: provider.APIGemini}
}

func readRequest(t *testing.T, s []byte) *llm.ChatRequest {
	t.Helper()
	var req llm.ChatRequest
	if err := json.Unmarshal(s, &req); err != nil {
		t.Fatal(err)
	}
	return &req
}

// Each case in testdata has in.json (the client's OpenAI request) and Gemini's answer,
// written from the API docs. The golden files are what the adapter sent and gave back.
func TestChat_Golden(t *testing.T) {
	for _, name := range []string{"text", "tools", "history"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			up := providertest.NewUpstream(t, 200, "application/json", providertest.Read(t, filepath.Join(dir, "upstream.json")))
			req := readRequest(t, providertest.Read(t, filepath.Join(dir, "in.json")))
			resp, err := newAdapter().Chat(context.Background(), conn(up.URL), req)
			if err != nil {
				t.Fatal(err)
			}
			r, body := up.Last(t)
			if want := "/models/" + req.Model + ":generateContent"; r.URL.Path != want || r.Header.Get("x-goog-api-key") != "AIza-test" || r.URL.RawQuery != "" {
				t.Errorf("request %s?%s with key %q, want %s with the key in the header", r.URL.Path, r.URL.RawQuery, r.Header.Get("x-goog-api-key"), want)
			}
			providertest.Golden(t, filepath.Join(dir, "want_request.json"), providertest.RawJSON(t, body))
			providertest.Golden(t, filepath.Join(dir, "want_response.json"), resp)
		})
	}
}

func TestChatStream_Golden(t *testing.T) {
	for _, name := range []string{"stream_text", "stream_tools"} {
		t.Run(name, func(t *testing.T) {
			dir := filepath.Join("testdata", name)
			up := providertest.NewUpstream(t, 200, "text/event-stream", providertest.Read(t, filepath.Join(dir, "upstream.sse")))
			req := readRequest(t, providertest.Read(t, filepath.Join(dir, "in.json")))
			s, err := newAdapter().ChatStream(context.Background(), conn(up.URL), req)
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			chunks := readAll(t, s)
			r, body := up.Last(t)
			if !strings.HasSuffix(r.URL.Path, ":streamGenerateContent") || r.URL.Query().Get("alt") != "sse" {
				t.Errorf("request %s?%s", r.URL.Path, r.URL.RawQuery)
			}
			providertest.Golden(t, filepath.Join(dir, "want_request.json"), providertest.RawJSON(t, body))
			providertest.Golden(t, filepath.Join(dir, "want_chunks.json"), chunks)
		})
	}
}

func readAll(t *testing.T, s provider.Stream) []*llm.ChatResponse {
	t.Helper()
	var chunks []*llm.ChatResponse
	for {
		ch, err := s.Recv()
		if err == io.EOF {
			return chunks
		}
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, ch)
	}
}

func TestChatStream_Broken(t *testing.T) {
	first := `data: {"candidates":[{"index":0,"content":{"parts":[{"text":"He"}]}}]}` + "\n\n"
	tests := []struct {
		name    string
		sse     string
		wantErr func(error) bool
	}{
		{"error event", first + `data: {"error":{"code":503,"message":"overloaded","status":"UNAVAILABLE"}}` + "\n\n",
			func(err error) bool {
				var up *provider.UpstreamError
				return errors.As(err, &up) && up.Message == "overloaded" && up.Type == "UNAVAILABLE"
			}},
		{"cut without finishReason", first, func(err error) bool { return errors.Is(err, io.ErrUnexpectedEOF) }},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := providertest.NewUpstream(t, 200, "text/event-stream", []byte(tt.sse))
			s, err := newAdapter().ChatStream(context.Background(), conn(up.URL), &llm.ChatRequest{Model: "m"})
			if err != nil {
				t.Fatal(err)
			}
			defer s.Close()
			if _, err := s.Recv(); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Recv(); !tt.wantErr(err) {
				t.Errorf("got %v", err)
			}
		})
	}
}

func TestErrors(t *testing.T) {
	tests := []struct {
		name       string
		status     int
		body       string
		wantStatus int
		wantCode   string
	}{
		{"bad request", 400, `{"error":{"code":400,"message":"Invalid value","status":"INVALID_ARGUMENT"}}`, 400, ""},
		{"bad key", 400, `{"error":{"code":400,"message":"API key not valid. Please pass a valid API key.","status":"INVALID_ARGUMENT",` +
			`"details":[{"@type":"type.googleapis.com/google.rpc.ErrorInfo","reason":"API_KEY_INVALID"}]}}`, 502, "provider_auth_failed"},
		{"forbidden", 403, `{"error":{"code":403,"message":"denied","status":"PERMISSION_DENIED"}}`, 502, "provider_auth_failed"},
		{"quota", 429, `{"error":{"code":429,"message":"quota","status":"RESOURCE_EXHAUSTED"}}`, 429, "rate_limit_exceeded"},
		{"unavailable", 503, `{"error":{"code":503,"message":"overloaded","status":"UNAVAILABLE"}}`, 502, "provider_error"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := providertest.NewUpstream(t, tt.status, "application/json", []byte(tt.body))
			_, err := newAdapter().Chat(context.Background(), conn(up.URL), &llm.ChatRequest{Model: "m"})
			got := provider.MapError(err)
			if got.HTTPStatus != tt.wantStatus || got.Code != tt.wantCode {
				t.Errorf("got %d %q, want %d %q (%v)", got.HTTPStatus, got.Code, tt.wantStatus, tt.wantCode, err)
			}
		})
	}
}

func TestUnsupported(t *testing.T) {
	tests := []struct {
		extra string
		param string // empty: accepted
	}{
		{`"logit_bias":{"1":2}`, "logit_bias"},
		{`"logprobs":true,"top_logprobs":3`, ""},
		{`"logprobs":false`, ""},
		{`"store":true`, "store"},
		{`"n":3`, ""},
		{`"seed":1`, ""},
		{`"frequency_penalty":0.3`, ""},
		{`"messages":[{"role":"user","content":[{"type":"image_url","image_url":{"url":"https://x/cat.png"}}]}]`, "messages[0].content[0].image_url.url"},
	}
	for _, tt := range tests {
		t.Run(tt.extra, func(t *testing.T) {
			up := providertest.NewUpstream(t, 200, "application/json", providertest.Read(t, "testdata/history/upstream.json"))
			body := `{"model":"m",` + tt.extra + `}`
			if !strings.Contains(tt.extra, `"messages"`) {
				body = `{"model":"m","messages":[{"role":"user","content":"hi"}],` + tt.extra + `}`
			}
			_, err := newAdapter().Chat(context.Background(), conn(up.URL), readRequest(t, []byte(body)))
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

func TestListModels(t *testing.T) {
	url := providertest.NewHandler(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("x-goog-api-key") != "AIza-test" {
			t.Errorf("key header = %q", r.Header.Get("x-goog-api-key"))
		}
		if r.URL.Query().Get("pageToken") == "" {
			io.WriteString(w, `{"models":[{"name":"models/gemini-2.5-flash","supportedGenerationMethods":["generateContent","countTokens"]},`+
				`{"name":"models/text-embedding-004","supportedGenerationMethods":["embedContent"]}],"nextPageToken":"p2"}`)
			return
		}
		io.WriteString(w, `{"models":[{"name":"models/gemini-2.5-pro","supportedGenerationMethods":["generateContent"]}]}`)
	})
	models, err := newAdapter().ListModels(context.Background(), conn(url))
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range models {
		ids = append(ids, m.ID)
	}
	if strings.Join(ids, ",") != "gemini-2.5-flash,gemini-2.5-pro" {
		t.Errorf("ids = %v", ids)
	}
}

func TestCmpRaw(t *testing.T) {
	tests := []struct{ in, want string }{
		{"", "{}"},
		{"{\n  \"city\": \"Paris\"\n}", `{"city":"Paris"}`},
		{`{"a":[1, 2]}`, `{"a":[1,2]}`},
		{"not json", "not json"},
	}
	for _, tt := range tests {
		if got := string(cmpRaw(json.RawMessage(tt.in))); got != tt.want {
			t.Errorf("cmpRaw(%q) = %q, want %q", tt.in, got, tt.want)
		}
	}
}
