package openai

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

func TestOllamaShow(t *testing.T) {
	conn := upstream(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/show" {
			t.Errorf("got %s %s, want POST /api/show (without /v1)", r.Method, r.URL.Path)
		}
		var body struct{ Model string }
		json.NewDecoder(r.Body).Decode(&body)
		switch body.Model {
		case "llama3.2":
			io.WriteString(w, `{"capabilities":["completion","tools"],"model_info":{"general.architecture":"llama","llama.context_length":131072}}`)
		case "qwen-vl":
			io.WriteString(w, `{"capabilities":["completion","vision","thinking"],"model_info":{"qwen2.context_length":32768}}`)
		case "nomic-embed-text":
			io.WriteString(w, `{"capabilities":["embedding"],"model_info":{"nomic-bert.context_length":2048}}`)
		default:
			w.WriteHeader(404)
			io.WriteString(w, `{"error":"model not found"}`)
		}
	})
	conn.BaseURL += "/v1" // the gateway keeps Ollama's OpenAI-compatible address

	tests := []struct {
		model string
		want  provider.ModelDetails
	}{
		{"llama3.2", provider.ModelDetails{Chat: true, Context: ptr[int64](131072), ToolCall: ptr(true), Reasoning: ptr(false), Attachment: ptr(false)}},
		{"qwen-vl", provider.ModelDetails{Chat: true, Context: ptr[int64](32768), ToolCall: ptr(false), Reasoning: ptr(true), Attachment: ptr(true)}},
		{"nomic-embed-text", provider.ModelDetails{Chat: false, Context: ptr[int64](2048), ToolCall: ptr(false), Reasoning: ptr(false), Attachment: ptr(false)}},
	}
	a := New(http.DefaultClient)
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			got, err := a.OllamaShow(context.Background(), conn, tt.model)
			if err != nil {
				t.Fatal(err)
			}
			if got.Chat != tt.want.Chat || *got.Context != *tt.want.Context || *got.ToolCall != *tt.want.ToolCall ||
				*got.Reasoning != *tt.want.Reasoning || *got.Attachment != *tt.want.Attachment {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
	if _, err := a.OllamaShow(context.Background(), conn, "missing"); err == nil {
		t.Error("want an error for an unknown model")
	}
}

func ptr[T any](v T) *T { return &v }
