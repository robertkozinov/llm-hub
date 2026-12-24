package server

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/sse"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// waitLog waits until the request log has n entries and returns them newest first:
// entries reach the database after the response.
func (g *gateway) waitLog(t *testing.T, n int) []store.LogEntry {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for {
		got, err := g.db.Log(context.Background(), store.LogQuery{Limit: 100})
		if err != nil {
			t.Fatal(err)
		}
		if len(got) >= n {
			if len(got) > n {
				t.Fatalf("log has %d entries, want %d: %+v", len(got), n, got)
			}
			return got
		}
		if time.Now().After(deadline) {
			t.Fatalf("log has %d entries after 2s, want %d", len(got), n)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func pricedModel(t *testing.T, g *gateway) {
	t.Helper()
	in, out := 1.0, 2.0
	if err := g.db.SyncModels(context.Background(), "fake", []store.Model{{Name: "m1", InputPrice: &in, OutputPrice: &out}}); err != nil {
		t.Fatal(err)
	}
}

func TestRequestLog_Entries(t *testing.T) {
	tests := []struct {
		name     string
		upstream http.Handler
		body     string
		password bool // send with a gateway password named "app" instead of the service one
		want     store.LogEntry
		cost     bool
	}{
		{
			name:     "plain",
			upstream: replyJSON(200, okResponse),
			body:     chatBody,
			password: true,
			want:     store.LogEntry{Provider: "fake", Model: "m1", Client: "app", Token: "app", Status: 200},
			cost:     true,
		},
		{
			name:     "stream",
			upstream: sseUpstream(true, chunk(0, "hi"), usageChunk),
			body:     streamBody,
			want:     store.LogEntry{Provider: "fake", Model: "m1", Client: "llmhub", Stream: true, Status: 200},
			cost:     true,
		},
		{
			name:     "provider error",
			upstream: replyJSON(500, `{"error":{"message":"boom"}}`),
			body:     chatBody,
			want:     store.LogEntry{Provider: "fake", Model: "m1", Client: "llmhub", Status: 502, ErrorCode: "provider_error"},
		},
		{
			name:     "stream cut by provider",
			upstream: sseUpstream(false, chunk(0, "he")),
			body:     streamBody,
			want:     store.LogEntry{Provider: "fake", Model: "m1", Client: "llmhub", Stream: true, Status: 200, ErrorCode: "provider_unavailable"},
		},
		{
			name:     "unknown provider",
			upstream: replyJSON(200, okResponse),
			body:     `{"model":"nope/m1","messages":[]}`,
			want:     store.LogEntry{Client: "llmhub", Status: 404, ErrorCode: "model_not_found"},
		},
		{
			name:     "bad JSON",
			upstream: replyJSON(200, okResponse),
			body:     `{`,
			want:     store.LogEntry{Client: "llmhub", Status: 400, ErrorCode: "invalid_json"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gw := newGateway(t, tt.upstream)
			pricedModel(t, gw)
			token := testToken
			if tt.password {
				token = gw.addToken(t, "app").Token
			}
			gw.callWith(t, "POST", "/v1/chat/completions", tt.body, map[string]string{"Authorization": "Bearer " + token})

			e := gw.waitLog(t, 1)[0]
			got := store.LogEntry{Provider: e.Provider, Model: e.Model, Client: e.Client, Token: e.Token,
				Stream: e.Stream, Status: e.Status, ErrorCode: e.ErrorCode}
			if got != tt.want {
				t.Errorf("entry = %+v, want %+v", got, tt.want)
			}
			if tt.cost {
				// okResponse: 5 + 7 tokens, usageChunk: 5 + 2; prices 1 and 2 USD per 1M.
				want := (5*1.0 + float64(*e.CompletionTokens)*2) / 1e6
				if e.CostUSD == nil || *e.CostUSD != want || *e.PromptTokens != 5 {
					t.Errorf("cost = %v, prompt = %v, want %v and 5", e.CostUSD, e.PromptTokens, want)
				}
			} else if e.CostUSD != nil && e.PromptTokens == nil {
				t.Errorf("cost = %v without tokens", *e.CostUSD)
			}
			if tt.want.Stream && tt.want.ErrorCode == "" && e.FirstTokenMS == nil {
				t.Error("first_token_ms is not set for a stream")
			}
			if !tt.want.Stream && e.FirstTokenMS != nil {
				t.Errorf("first_token_ms = %d for a plain request", *e.FirstTokenMS)
			}
		})
	}
}

func TestRequestLog_NotForOtherRoutes(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	gw.call(t, "GET", "/v1/models", "")
	gw.call(t, "GET", "/api/status", "")
	gw.callWith(t, "POST", "/v1/chat/completions", chatBody, map[string]string{"Authorization": "Bearer wrong"})
	gw.call(t, "POST", "/v1/chat/completions", chatBody)
	gw.waitLog(t, 1)
}

// blockingUpstream sends one chunk and then waits until the request is cancelled.
func blockingUpstream(cancelled chan<- struct{}) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		io.Copy(io.Discard, r.Body)
		io.WriteString(w, "data: "+chunk(0, "he")+"\n\n")
		w.(http.Flusher).Flush()
		<-r.Context().Done()
		if cancelled != nil {
			close(cancelled)
		}
	}
}

func openStream(t *testing.T, gw *gateway, ctx context.Context) (*http.Response, *sse.Reader) {
	t.Helper()
	req, _ := http.NewRequestWithContext(ctx, "POST", gw.url+"/v1/chat/completions", strings.NewReader(streamBody))
	req.Header.Set("Authorization", "Bearer "+testToken)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	events := sse.NewReader(resp.Body, 0)
	if _, err := events.Next(); err != nil {
		t.Fatalf("first chunk: %v", err)
	}
	return resp, events
}

func TestRequestLog_ClientClosed(t *testing.T) {
	gw := newGateway(t, blockingUpstream(nil))
	ctx, cancel := context.WithCancel(t.Context())
	openStream(t, gw, ctx)
	cancel()
	e := gw.waitLog(t, 1)[0]
	if e.ErrorCode != "client_closed" || e.Status != 200 || e.FirstTokenMS == nil {
		t.Errorf("entry = %+v, want client_closed after status 200 with first_token_ms", e)
	}
}

func TestStopRequests_StreamGetsErrorAndLogEntry(t *testing.T) {
	cancelled := make(chan struct{})
	gw := newGateway(t, blockingUpstream(cancelled))
	_, events := openStream(t, gw, t.Context())

	gw.srv.StopRequests(time.Second)

	ev, err := events.Next()
	if err != nil {
		t.Fatalf("want an error event, got %v", err)
	}
	var e apiError
	if json.Unmarshal(ev.Data, &e); e.Error.Code != "gateway_shutting_down" || e.Error.Message != "gateway is shutting down" {
		t.Errorf("event = %s, want the gateway_shutting_down error", ev.Data)
	}
	if _, err := events.Next(); err != io.EOF {
		t.Errorf("after the error: %v, want the end of the stream without [DONE]", err)
	}
	select {
	case <-cancelled:
	case <-time.After(time.Second):
		t.Error("provider request was not cancelled")
	}
	gw.srv.Close() // writes the queue out
	got, err := gw.db.Log(context.Background(), store.LogQuery{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0].ErrorCode != "gateway_shutting_down" {
		t.Errorf("log = %+v, want one gateway_shutting_down entry", got)
	}
}

func TestLogAPI(t *testing.T) {
	gw := newGateway(t, replyJSON(200, okResponse))
	pricedModel(t, gw)
	for range 3 {
		gw.call(t, "POST", "/v1/chat/completions", chatBody)
	}
	gw.call(t, "POST", "/v1/chat/completions", `{"model":"nope/x","messages":[]}`)
	gw.waitLog(t, 4)

	resp, body := gw.call(t, "GET", "/api/log?limit=2&since=1h", "")
	if resp.StatusCode != 200 {
		t.Fatalf("GET /api/log: %d %s", resp.StatusCode, body)
	}
	var list struct {
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &list); err != nil || len(list.Data) != 2 {
		t.Fatalf("GET /api/log: %s", body)
	}
	newest := list.Data[0]
	if newest["error_code"] != "model_not_found" || newest["cost_usd"] != nil || newest["provider"] != "" || newest["usage_estimated"] != false {
		t.Errorf("newest = %v", newest)
	}
	if list.Data[1]["error_code"] != nil || list.Data[1]["cost_usd"] == nil || list.Data[1]["client"] != "llmhub" {
		t.Errorf("second = %v", list.Data[1])
	}

	resp, body = gw.call(t, "GET", "/api/log?before="+jsonNumber(list.Data[1]["id"]), "")
	if err := json.Unmarshal(body, &list); err != nil || len(list.Data) != 2 {
		t.Fatalf("next page: %d %s", resp.StatusCode, body)
	}

	resp, body = gw.call(t, "GET", "/api/log/summary?by=provider&since=7d", "")
	if resp.StatusCode != 200 {
		t.Fatalf("summary: %d %s", resp.StatusCode, body)
	}
	jsonEqual(t, []byte(`{"by":"provider","data":[
		{"key":"fake","requests":3,"errors":0,"prompt_tokens":15,"completion_tokens":21,"cost_usd":0.000057,"estimated_cost_usd":0,"unpriced_requests":0,"avg_latency_ms":0},
		{"key":"","requests":1,"errors":1,"prompt_tokens":0,"completion_tokens":0,"cost_usd":0,"estimated_cost_usd":0,"unpriced_requests":1,"avg_latency_ms":0}]}`),
		zeroLatency(t, body))
}

func jsonNumber(v any) string {
	b, _ := json.Marshal(v)
	return string(b)
}

// zeroLatency makes avg_latency_ms stable for comparison.
func zeroLatency(t *testing.T, body []byte) []byte {
	t.Helper()
	var v struct {
		By   string           `json:"by"`
		Data []map[string]any `json:"data"`
	}
	if err := json.Unmarshal(body, &v); err != nil {
		t.Fatal(err)
	}
	for _, g := range v.Data {
		g["avg_latency_ms"] = 0
	}
	out, _ := json.Marshal(v)
	return out
}

func TestLogAPI_Errors(t *testing.T) {
	gw := newGateway(t)
	tests := []string{
		"/api/log?since=yesterday",
		"/api/log?since=-1h",
		"/api/log?limit=0",
		"/api/log?limit=5000",
		"/api/log?before=x",
		"/api/log/summary?by=day",
		"/api/log/summary?since=3x",
	}
	for _, path := range tests {
		t.Run(path, func(t *testing.T) {
			resp, body := gw.call(t, "GET", path, "")
			wantError(t, resp, body, http.StatusBadRequest, "invalid_parameter")
		})
	}
	tc := gw.addToken(t, "app")
	if got := gw.callAs(t, tc.Token, "GET", "/api/log"); got != http.StatusForbidden {
		t.Errorf("GET /api/log with a gateway password: %d, want 403", got)
	}
}

func TestStatus_DroppedCounter(t *testing.T) {
	gw := newGateway(t)
	resp, body := gw.call(t, "GET", "/api/status", "")
	if resp.StatusCode != 200 || !strings.Contains(string(body), `"request_log":{"dropped":0}`) {
		t.Errorf("status: %d %s", resp.StatusCode, body)
	}
}
