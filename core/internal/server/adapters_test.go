package server

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/provider/anthropic"
	"github.com/robertkozinov/llm-hub/core/internal/provider/gemini"
	"github.com/robertkozinov/llm-hub/core/internal/provider/openai"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// nativeGateway puts the built-in providers anthropic and google in front of fake
// upstreams, with the adapters serve uses.
func nativeGateway(t *testing.T, anthropicUp, googleUp http.Handler) *gateway {
	t.Helper()
	db := openTestDB(t)
	keys := newTestSecrets()
	for code, h := range map[string]http.Handler{"anthropic": anthropicUp, "google": googleUp} {
		up := newUpstream(t, h)
		saveProvider(t, db, store.Provider{Code: code, Name: code, Kind: provider.KindCloud, BaseURL: up, KeychainRef: code})
		keys.Set(code, "key-"+code)
	}
	return startGateway(t, db, keys, func(d *Deps) {
		d.Adapter = provider.Mux{
			provider.APIOpenAI:    openai.New(http.DefaultClient),
			provider.APIAnthropic: anthropic.New(http.DefaultClient),
			provider.APIGemini:    gemini.New(http.DefaultClient),
		}
	})
}

func TestNativeAdapters_ThroughGateway(t *testing.T) {
	var anthropicCalls atomic.Int32
	anthropicUp := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		anthropicCalls.Add(1)
		var body map[string]any
		json.NewDecoder(r.Body).Decode(&body)
		if r.URL.Path != "/messages" || r.Header.Get("x-api-key") != "key-anthropic" || body["max_tokens"] != float64(4096) {
			t.Errorf("anthropic got %s, key %q, max_tokens %v", r.URL.Path, r.Header.Get("x-api-key"), body["max_tokens"])
		}
		if body["stream"] == true {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "event: message_start\ndata: {\"type\":\"message_start\",\"message\":{\"id\":\"m\",\"model\":\"claude-x\",\"usage\":{\"input_tokens\":3}}}\n\n"+
				"event: content_block_delta\ndata: {\"type\":\"content_block_delta\",\"index\":0,\"delta\":{\"type\":\"text_delta\",\"text\":\"Hi\"}}\n\n"+
				"event: message_delta\ndata: {\"type\":\"message_delta\",\"delta\":{\"stop_reason\":\"end_turn\"},\"usage\":{\"output_tokens\":1}}\n\n"+
				"event: message_stop\ndata: {\"type\":\"message_stop\"}\n\n")
			return
		}
		io.WriteString(w, `{"id":"m","model":"claude-x","content":[{"type":"text","text":"Hi"}],"stop_reason":"end_turn","usage":{"input_tokens":3,"output_tokens":1}}`)
	})
	googleUp := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/models/gemini-x:generateContent" || r.Header.Get("x-goog-api-key") != "key-google" {
			t.Errorf("google got %s, key %q", r.URL.Path, r.Header.Get("x-goog-api-key"))
		}
		io.WriteString(w, `{"candidates":[{"index":0,"content":{"parts":[{"text":"Hi"}]},"finishReason":"STOP"}],"responseId":"g"}`)
	})
	gw := nativeGateway(t, anthropicUp, googleUp)

	for _, model := range []string{"anthropic/claude-x", "google/gemini-x"} {
		resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"`+model+`","messages":[{"role":"user","content":"hi"}]}`)
		if resp.StatusCode != 200 || !strings.Contains(string(body), `"content":"Hi"`) || !strings.Contains(string(body), `"model":"`+strings.Split(model, "/")[0]) {
			t.Errorf("%s: %d %s", model, resp.StatusCode, body)
		}
	}

	resp, raw := gw.call(t, "POST", "/v1/chat/completions", `{"model":"anthropic/claude-x","stream":true,"messages":[{"role":"user","content":"hi"}]}`)
	events := readEvents(t, raw)
	if resp.StatusCode != 200 || len(events) != 4 || events[3] != "[DONE]" || strings.Contains(string(raw), "usage") {
		t.Errorf("stream: %d %s", resp.StatusCode, raw)
	}

	before := anthropicCalls.Load()
	resp, body := gw.call(t, "POST", "/v1/chat/completions", `{"model":"anthropic/claude-x","seed":1,"messages":[]}`)
	e := wantError(t, resp, body, http.StatusBadRequest, "unsupported_parameter")
	if !strings.Contains(string(body), `"param":"seed"`) || anthropicCalls.Load() != before {
		t.Errorf("unsupported: %+v %s", e, body)
	}
}

func newUpstream(t *testing.T, h http.Handler) string {
	t.Helper()
	up := httptest.NewServer(h)
	t.Cleanup(up.Close)
	return up.URL
}
