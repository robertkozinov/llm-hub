package server

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/sse"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// hangingUpstream sends the events and then waits until the request is cancelled.
func hangingUpstream(events ...string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		sseUpstream(false, events...)(w, r)
		<-r.Context().Done()
	}
}

const (
	anthropicStart = `{"type":"message_start","message":{"id":"m","model":"claude-x","usage":{"input_tokens":1000,"cache_read_input_tokens":200,"output_tokens":1}}}`
	anthropicText  = `{"type":"content_block_delta","index":0,"delta":{"type":"text_delta","text":"abcdefgh"}}`
	anthropicEnd   = `{"type":"message_delta","delta":{"stop_reason":"end_turn"},"usage":{"output_tokens":77}}`
	geminiText     = `{"candidates":[{"index":0,"content":{"parts":[{"text":"abcdefgh"}]}}],"usageMetadata":{"promptTokenCount":1000,"candidatesTokenCount":33,"thoughtsTokenCount":7},"responseId":"g"}`
)

// A stream the client leaves still costs money: the log must have its tokens and cost.
func TestRequestLog_InterruptedStreamHasCost(t *testing.T) {
	tests := []struct {
		name           string
		model          string
		events         []string
		read           int // chunks the client reads before it leaves
		wantPrompt     int64
		wantCompletion int64
		wantEstimated  bool
	}{
		// "hi" with the message overhead is 5 tokens, 8 Latin letters are 2.
		{"openai: nothing known", "fake/m1", []string{chunk(0, "abcdefgh")}, 1, 5, 2, true},
		{"anthropic: exact prompt", "anthropic/m1", []string{anthropicStart, anthropicText}, 2, 1200, 2, true},
		{"anthropic: all counted", "anthropic/m1", []string{anthropicStart, anthropicText, anthropicEnd}, 3, 1200, 77, false},
		{"gemini: snapshot", "google/m1", []string{geminiText}, 1, 1000, 40, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			up := hangingUpstream(tt.events...)
			gw := newGateway(t, up)
			if !strings.HasPrefix(tt.model, "fake/") {
				gw = nativeGateway(t, up, up)
			}
			code, _, _ := strings.Cut(tt.model, "/")
			in, out := 1.0, 2.0
			if err := gw.db.SyncModels(t.Context(), code, []store.Model{{Name: "m1", InputPrice: &in, OutputPrice: &out}}); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			body := strings.Replace(streamBody, "fake/m1", tt.model, 1)
			req, _ := http.NewRequestWithContext(ctx, "POST", gw.url+"/v1/chat/completions", strings.NewReader(body))
			req.Header.Set("Authorization", "Bearer "+testToken)
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			defer resp.Body.Close()
			events := sse.NewReader(resp.Body, 0)
			for range tt.read {
				if _, err := events.Next(); err != nil {
					t.Fatal(err)
				}
			}
			cancel()

			e := gw.waitLog(t, 1)[0]
			if e.ErrorCode != "client_closed" {
				t.Errorf("error code = %q, want client_closed", e.ErrorCode)
			}
			wantUsage(t, e, tt.wantPrompt, tt.wantCompletion, tt.wantEstimated)
		})
	}
}

func TestRequestLog_CutByProviderHasCost(t *testing.T) {
	gw := newGateway(t, sseUpstream(false, chunk(0, "abcdefgh")))
	pricedModel(t, gw)
	gw.call(t, "POST", "/v1/chat/completions", streamBody)
	wantUsage(t, gw.waitLog(t, 1)[0], 5, 2, true)
}

// The agent loop writes its own log entries.
func TestRequestLog_InterruptedAgentTurnHasCost(t *testing.T) {
	env := &agentEnv{gw: newGateway(t, hangingUpstream(chunk(0, "abcdefgh")))}
	pricedModel(t, env.gw)
	conv := env.newConversation(t, `{"model":"fake/m1"}`)

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	env.post(t, ctx, conv, `{"content":"hi"}`, func(ev event) {
		if ev.str("type") == "delta" {
			cancel()
		}
	})
	e := env.gw.waitLog(t, 1)[0]
	if e.ErrorCode != "client_closed" {
		t.Errorf("error code = %q, want client_closed", e.ErrorCode)
	}
	wantUsage(t, e, 5, 2, true)
}

// wantUsage checks the tokens and the cost at 1 and 2 USD per 1M.
func wantUsage(t *testing.T, e store.LogEntry, prompt, completion int64, estimated bool) {
	t.Helper()
	if e.PromptTokens == nil || e.CompletionTokens == nil || e.CostUSD == nil {
		t.Fatalf("tokens or cost are lost: %+v", e)
	}
	if *e.PromptTokens != prompt || *e.CompletionTokens != completion {
		t.Errorf("tokens = %d/%d, want %d/%d", *e.PromptTokens, *e.CompletionTokens, prompt, completion)
	}
	if e.UsageEstimated != estimated {
		t.Errorf("estimated = %v, want %v", e.UsageEstimated, estimated)
	}
	if want := float64(prompt+2*completion) / 1e6; *e.CostUSD-want > 1e-12 || want-*e.CostUSD > 1e-12 {
		t.Errorf("cost = %v, want %v", *e.CostUSD, want)
	}
}
