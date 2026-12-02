package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

const okResponse = `{"id":"c1","object":"chat.completion","created":1,"model":"gpt-4o-2024-08-06",
	"choices":[{"index":0,"message":{"role":"assistant","content":"hello"},"finish_reason":"stop"}],
	"usage":{"prompt_tokens":5,"completion_tokens":7,"total_tokens":12},"x_provider_field":1}`

const chatBody = `{"model":"fake/m1","messages":[{"role":"user","content":"hi"}]}`

const modelsResponse = `{"object":"list","data":[
	{"id":"m1","object":"model","created":1,"owned_by":"someone"},
	{"id":"m2","object":"model","created":2,"owned_by":"someone"}]}`

func TestAuth(t *testing.T) {
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if r.URL.Path == "/models" {
			io.WriteString(w, modelsResponse)
			return
		}
		io.WriteString(w, okResponse)
	}))
	routes := []struct{ method, path, body string }{
		{"POST", "/v1/chat/completions", chatBody},
		{"GET", "/v1/models", ""},
	}
	tests := []struct {
		name   string
		header string
		ok     bool
	}{
		{"no header", "", false},
		{"wrong password", "Bearer wrong", false},
		{"basic scheme", "Basic " + testToken, false},
		{"password prefix only", "Bearer " + testToken[:10], false},
		{"right password", "Bearer " + testToken, true},
		{"scheme in lower case", "bearer " + testToken, true},
	}
	for _, rt := range routes {
		for _, tt := range tests {
			t.Run(rt.path+"/"+tt.name, func(t *testing.T) {
				h := map[string]string{}
				if tt.header != "" {
					h["Authorization"] = tt.header
				}
				resp, body := gw.callWith(t, rt.method, rt.path, rt.body, h)
				if tt.ok {
					if resp.StatusCode != http.StatusOK {
						t.Errorf("status = %d, want 200; body %s", resp.StatusCode, body)
					}
					return
				}
				wantError(t, resp, body, http.StatusUnauthorized, "invalid_api_key")
			})
		}
	}
}

func TestChat_NonStream(t *testing.T) {
	gw := newGateway(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if body["model"] != "m1" {
			t.Errorf("provider got model %v, want m1", body["model"])
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+testAPIKey {
			t.Errorf("provider got Authorization %q, want the provider key", got)
		}
		io.WriteString(w, okResponse)
	}))

	resp, body := gw.call(t, "POST", "/v1/chat/completions", chatBody)
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", resp.StatusCode, body)
	}
	want := strings.Replace(okResponse, `"model":"gpt-4o-2024-08-06"`, `"model":"fake/gpt-4o-2024-08-06"`, 1)
	jsonEqual(t, []byte(want), body)
}

func TestChat_ProviderWithoutKey(t *testing.T) {
	second := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		if _, ok := r.Header["Authorization"]; ok {
			t.Error("provider without a key must get no Authorization header")
		}
		io.WriteString(w, okResponse)
	})
	gw := newGateway(t, replyJSON(200, okResponse), second)
	if resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"fake2/m1","messages":[]}`); resp.StatusCode != 200 {
		t.Errorf("status = %d; body %s", resp.StatusCode, body)
	}
}

// A cloud provider without a key is answered by the gateway: the provider gets no request,
// and neither /v1/models nor the client sees an error that looks like a wrong key.
func TestProviderKeyMissing(t *testing.T) {
	var calls atomic.Int32
	up := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		io.WriteString(w, okResponse)
	}))
	t.Cleanup(up.Close)
	db := openTestDB(t)
	// The entry points at the keychain, but the key is not there (deleted in Keychain Access).
	saveProvider(t, db, store.Provider{Code: "openai", Name: "OpenAI", Kind: provider.KindCloud, BaseURL: up.URL, KeychainRef: "openai"})
	gw := startGateway(t, db, newTestSecrets(), nil)

	for _, stream := range []string{"false", "true"} {
		resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"openai/gpt-4o","messages":[],"stream":`+stream+`}`)
		e := wantError(t, resp, body, http.StatusFailedDependency, "provider_key_missing")
		if !strings.Contains(e.Error.Message, "llmhub keys add openai") {
			t.Errorf("message %q has no hint", e.Error.Message)
		}
	}
	resp, body := gw.call(t, "GET", "/v1/models", "")
	if resp.StatusCode != http.StatusOK {
		t.Errorf("/v1/models: status %d; body %s", resp.StatusCode, body)
	}
	jsonEqual(t, []byte(`{"object":"list","data":[]}`), body)
	if n := calls.Load(); n != 0 {
		t.Errorf("provider got %d requests, want none", n)
	}
}

// A keychain failure for one provider leaves the others working, and the details go
// to the log, not to the client.
func TestSecretStoreFailure(t *testing.T) {
	db := openTestDB(t)
	saveProvider(t, db, store.Provider{Code: "openai", Name: "OpenAI", Kind: provider.KindCloud, BaseURL: "http://127.0.0.1:1", KeychainRef: "openai"})
	up := httptest.NewServer(replyJSON(200, modelsResponse))
	t.Cleanup(up.Close)
	saveProvider(t, db, store.Provider{Code: "local", Name: "local", Kind: provider.KindLocal, BaseURL: up.URL})
	keys := newTestSecrets()
	keys.fail(errors.New("keychain: read openai: exit status 51"), nil, nil)
	gw := startGateway(t, db, keys, nil)

	resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"openai/gpt-4o","messages":[]}`)
	e := wantError(t, resp, body, http.StatusServiceUnavailable, "secret_store_unavailable")
	if strings.Contains(e.Error.Message, "exit status") {
		t.Errorf("message %q leaks keychain details", e.Error.Message)
	}
	gw.logs.waitFor(t, "exit status 51")

	resp, body = gw.call(t, "GET", "/v1/models", "")
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "local/m1") {
		t.Errorf("/v1/models: status %d, body %s; want the local provider's models", resp.StatusCode, body)
	}
}

func TestChat_RequestErrors(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"bare model", `{"model":"m1","messages":[]}`, 404, "model_not_found"},
		{"unknown provider", `{"model":"nope/m1","messages":[]}`, 404, "model_not_found"},
		{"empty model", `{"messages":[]}`, 400, "invalid_model"},
		{"bad JSON", `{`, 400, ""},
		{"not an object", `[1,2]`, 400, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			resp, body := gw.call(t, "POST", "/v1/chat/completions", tt.body)
			e := wantError(t, resp, body, tt.status, tt.code)
			if e.Error.Type != "invalid_request_error" {
				t.Errorf("type = %q, want invalid_request_error", e.Error.Type)
			}
		})
	}
}

func TestChat_BodySizeLimit(t *testing.T) {
	var gotBig atomic.Bool
	lowLimit := func(d *Deps) { d.MaxBodyBytes = 1 << 20 } // the real 32 MB takes seconds under -race
	gw := newGatewayWith(t, lowLimit, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n, _ := io.Copy(io.Discard, r.Body)
		gotBig.Store(n > 1<<19)
		io.WriteString(w, okResponse)
	}))
	body := func(size int) string {
		return `{"model":"fake/m1","messages":[{"role":"user","content":"` + strings.Repeat("a", size) + `"}]}`
	}

	resp, data := gw.call(t, "POST", "/v1/chat/completions", body(1<<20+1))
	wantError(t, resp, data, http.StatusRequestEntityTooLarge, "request_too_large")

	resp, data = gw.call(t, "POST", "/v1/chat/completions", body(1<<20-100))
	if resp.StatusCode != http.StatusOK || !gotBig.Load() {
		t.Errorf("under the limit: status = %d, provider got the body = %v; %.200s", resp.StatusCode, gotBig.Load(), data)
	}
}

func TestChat_UpstreamErrors(t *testing.T) {
	tests := []struct {
		name           string
		upstream       http.HandlerFunc
		status         int
		code           string
		wantRetryAfter string
	}{
		{"provider 401", replyJSON(401, `{"error":{"message":"bad key"}}`), 502, "provider_auth_failed", ""},
		{"provider 429", func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Retry-After", "5")
			replyJSON(429, `{"error":{"message":"slow down"}}`)(w, r)
		}, 429, "rate_limit_exceeded", "5"},
		{"provider 500", replyJSON(500, `{"error":{"message":"oops"}}`), 502, "provider_error", ""},
		{"provider 400", replyJSON(400, `{"error":{"message":"bad","code":"invalid_value"}}`), 400, "invalid_value", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newGateway(t, tt.upstream)
			resp, body := gw.call(t, "POST", "/v1/chat/completions", chatBody)
			wantError(t, resp, body, tt.status, tt.code)
			if got := resp.Header.Get("Retry-After"); got != tt.wantRetryAfter {
				t.Errorf("Retry-After = %q, want %q", got, tt.wantRetryAfter)
			}
		})
	}
}

func TestModels(t *testing.T) {
	gw := newGateway(t, replyJSON(200, modelsResponse), replyJSON(500, `{"error":{"message":"down"}}`))

	resp, body := gw.call(t, "GET", "/v1/models", "")
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d; body %s", resp.StatusCode, body)
	}
	jsonEqual(t, []byte(`{"object":"list","data":[
		{"id":"fake/m1","object":"model","created":1,"owned_by":"fake"},
		{"id":"fake/m2","object":"model","created":2,"owned_by":"fake"}]}`), body)
	gw.logs.waitFor(t, "fake2")
}

func TestModels_AllProvidersFail(t *testing.T) {
	gw := newGateway(t, replyJSON(500, `{"error":{"message":"down"}}`), replyJSON(401, `{"error":{"message":"bad key"}}`))

	resp, body := gw.call(t, "GET", "/v1/models", "")
	e := wantError(t, resp, body, http.StatusBadGateway, "provider_unavailable")
	for _, s := range []string{"fake:", "fake2:", "down", "bad key"} {
		if !strings.Contains(e.Error.Message, s) {
			t.Errorf("message %q does not mention %q", e.Error.Message, s)
		}
	}
	if strings.Contains(e.Error.Message, testAPIKey) {
		t.Error("message leaks the provider key")
	}
}

func TestUnknownRouteAndMethod(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))

	resp, body := gw.call(t, "GET", "/v1/embeddings", "")
	wantError(t, resp, body, http.StatusNotFound, "unknown_url")

	resp, body = gw.call(t, "GET", "/v1/chat/completions", "")
	wantError(t, resp, body, http.StatusMethodNotAllowed, "method_not_allowed")
	if got := resp.Header.Get("Allow"); got != "POST" {
		t.Errorf("Allow = %q, want POST", got)
	}

	resp, body = gw.call(t, "POST", "/v1/models", "")
	wantError(t, resp, body, http.StatusMethodNotAllowed, "method_not_allowed")
}

func TestNoCORSHeaders(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	for _, method := range []string{"OPTIONS", "POST"} {
		resp, _ := gw.callWith(t, method, "/v1/chat/completions", chatBody, map[string]string{
			"Origin":        "https://evil.example",
			"Authorization": "Bearer " + testToken,
		})
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("%s: Access-Control-Allow-Origin = %q, want none", method, got)
		}
	}
}

func TestLogs_NoSecretsOrContent(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	gw.call(t, "POST", "/v1/chat/completions", `{"model":"fake/m1","messages":[{"role":"user","content":"my secret diary"}]}`)

	logs := gw.logs.waitFor(t, "status=200")
	for _, s := range []string{"provider=fake", "model=m1", "path=/v1/chat/completions"} {
		if !strings.Contains(logs, s) {
			t.Errorf("log does not contain %q:\n%s", s, logs)
		}
	}
	for _, secret := range []string{testToken, testAPIKey, "secret diary"} {
		if strings.Contains(logs, secret) {
			t.Errorf("log leaks %q:\n%s", secret, logs)
		}
	}
}

// Provider error messages may quote the API key or the user's text, so they go to the client but never to the log.
func TestLogs_NoProviderErrorText(t *testing.T) {
	const secret = "Incorrect API key provided: sk-ab***xyz, request was: my secret diary"
	errBody := `{"error":{"message":"` + secret + `","type":"invalid_request_error","code":"invalid_api_key"}}`
	tests := []struct {
		name     string
		upstream http.HandlerFunc
		method   string
		path     string
		body     string
		wantLog  string
	}{
		{"plain request", replyJSON(401, errBody), "POST", "/v1/chat/completions", chatBody, "status=401"},
		{"stream before start", replyJSON(401, errBody), "POST", "/v1/chat/completions", streamBody, "status=401"},
		{"error event mid-stream", sseUpstream(false, chunk(0, "he"), errBody), "POST", "/v1/chat/completions", streamBody, "code=invalid_api_key"},
		{"models", replyJSON(500, errBody), "GET", "/v1/models", "", "status=500"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newGateway(t, tt.upstream)
			_, body := gw.call(t, tt.method, tt.path, tt.body)
			if !strings.Contains(string(body), "sk-ab***xyz") {
				t.Errorf("client must still get the provider's message: %s", body)
			}
			logs := gw.logs.waitFor(t, tt.wantLog)
			for _, s := range []string{"sk-ab", "secret diary"} {
				if strings.Contains(logs, s) {
					t.Errorf("log leaks %q:\n%s", s, logs)
				}
			}
		})
	}
}

func TestLogProviderError_DropsURL(t *testing.T) {
	logs := &syncBuffer{}
	s := &Server{Deps: Deps{Logger: slog.New(slog.NewTextHandler(logs, nil))}}
	err := fmt.Errorf("fake: %w", &url.Error{Op: "Post", URL: "https://host/v1/chat/completions?key=sk-secret", Err: errors.New("connection refused")})

	s.logProviderError("provider error", "fake", err)
	if out := logs.String(); strings.Contains(out, "sk-secret") || !strings.Contains(out, "connection refused") {
		t.Errorf("want the network error without the URL:\n%s", out)
	}
}
