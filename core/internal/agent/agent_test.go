package agent

import (
	"context"
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

func TestAccumulator(t *testing.T) {
	tests := []struct {
		name   string
		deltas []string
		want   string
	}{
		{
			"anthropic thinking and a tool call",
			[]string{
				`{"role":"assistant","content":""}`,
				`{"reasoning":"Need the ","reasoning_details":[{"type":"reasoning.text","text":"Need the ","format":"anthropic-claude-v1","index":0}]}`,
				`{"reasoning":"tool.","reasoning_details":[{"type":"reasoning.text","text":"tool.","format":"anthropic-claude-v1","index":0}]}`,
				`{"reasoning_details":[{"type":"reasoning.text","signature":"sig-D","format":"anthropic-claude-v1","index":0}]}`,
				`{"content":"Checking."}`,
				`{"tool_calls":[{"index":0,"id":"toolu_9","type":"function","function":{"name":"get_weather","arguments":""}}]}`,
				`{"tool_calls":[{"index":0,"function":{"arguments":"{\"city\": \"Pa"}}]}`,
				`{"tool_calls":[{"index":0,"function":{"arguments":"ris\"}"}}]}`,
			},
			`{"role":"assistant","content":"Checking.","reasoning":"Need the tool.",
				"reasoning_details":[{"type":"reasoning.text","text":"Need the tool.","signature":"sig-D","format":"anthropic-claude-v1","index":0}],
				"tool_calls":[{"id":"toolu_9","type":"function","function":{"name":"get_weather","arguments":"{\"city\": \"Paris\"}"}}]}`,
		},
		{
			"gemini thought signature on a tool call",
			[]string{
				`{"role":"assistant","content":"Checking."}`,
				`{"tool_calls":[{"index":0,"id":"c1","type":"function","function":{"name":"f","arguments":"{}"},"extra_content":{"google":{"thought_signature":"sig-9"}}}]}`,
			},
			`{"role":"assistant","content":"Checking.",
				"tool_calls":[{"id":"c1","type":"function","function":{"name":"f","arguments":"{}"},"extra_content":{"google":{"thought_signature":"sig-9"}}}]}`,
		},
		{
			"provider_content comes whole",
			[]string{`{"content":"2-0"}`, `{"provider_content":{"format":"anthropic-claude-v1","content":[]}}`},
			`{"role":"assistant","content":"2-0","provider_content":{"format":"anthropic-claude-v1","content":[]}}`,
		},
		{"nothing", []string{`{"role":"assistant"}`}, `{"role":"assistant","content":null}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var acc accumulator
			for _, d := range tt.deltas {
				var m llm.Message
				if err := json.Unmarshal([]byte(d), &m); err != nil {
					t.Fatal(err)
				}
				acc.add(&m)
			}
			got, err := json.Marshal(acc.message(true))
			if err != nil {
				t.Fatal(err)
			}
			var w, g any
			json.Unmarshal([]byte(tt.want), &w)
			json.Unmarshal(got, &g)
			if !reflect.DeepEqual(w, g) {
				t.Errorf("message\n got: %s\nwant: %s", got, tt.want)
			}
		})
	}
}

func TestToolName(t *testing.T) {
	tests := []struct{ server, tool, want string }{
		{"github", "create_issue", "github__create_issue"},
		{"my.server", "read file", "my_server__read_file"},
		{strings.Repeat("s", 40), strings.Repeat("t", 40), strings.Repeat("s", 40) + "__" + strings.Repeat("t", 22)},
	}
	for _, tt := range tests {
		if got := toolName(tt.server, tt.tool); got != tt.want {
			t.Errorf("toolName(%q, %q) = %q, want %q", tt.server, tt.tool, got, tt.want)
		}
	}
}

func TestModelText(t *testing.T) {
	tests := []struct{ content, want string }{
		{`[{"type":"text","text":"a"},{"type":"text","text":"b"}]`, "a\nb"},
		{`[{"type":"image","data":"x","mimeType":"image/png"}]`, `{"type":"image","data":"x","mimeType":"image/png"}`},
		{`"plain"`, `"plain"`},
	}
	for _, tt := range tests {
		if got := modelText(json.RawMessage(tt.content)); got != tt.want {
			t.Errorf("modelText(%s) = %q, want %q", tt.content, got, tt.want)
		}
	}
}

// A decision that lands as the wait times out still counts, and only once.
func TestApprovals_DecideRacesTimeout(t *testing.T) {
	for range 200 {
		a := NewApprovals()
		ch := a.register(1)
		done := make(chan bool)
		go func() { done <- a.Decide(1, Once) }()
		d, err := a.await(context.Background(), 1, ch, time.Microsecond)
		decided := <-done
		if decided != (err == nil) || (decided && d != Once) {
			t.Fatalf("Decide = %v, await = %q, %v: a decision was lost or invented", decided, d, err)
		}
		if a.Decide(1, Deny) {
			t.Fatal("a second decision was accepted")
		}
	}
}
