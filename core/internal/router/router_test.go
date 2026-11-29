package router

import (
	"strings"
	"sync"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/config"
)

func newTestRouter() *Router {
	return New([]config.Provider{
		{Code: "openai", BaseURL: "https://api.openai.com/v1"},
		{Code: "groq", BaseURL: "https://api.groq.com/openai/v1"},
		{Code: "openai-work", BaseURL: "https://api.openai.com/v1"},
	})
}

func TestResolve(t *testing.T) {
	tests := []struct {
		model        string
		wantProvider string
		wantModel    string
	}{
		{"openai/gpt-4o", "openai", "gpt-4o"},
		{"groq/meta-llama/llama-4-scout", "groq", "meta-llama/llama-4-scout"},
		{"openai-work/gpt-4o", "openai-work", "gpt-4o"},
	}
	r := newTestRouter()
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			got, apiErr := r.Resolve(tt.model)
			if apiErr != nil {
				t.Fatalf("unexpected error: %v", apiErr)
			}
			if got.Provider.Code != tt.wantProvider || got.Model != tt.wantModel {
				t.Errorf("got %s / %s, want %s / %s", got.Provider.Code, got.Model, tt.wantProvider, tt.wantModel)
			}
		})
	}
}

func TestResolve_Errors(t *testing.T) {
	tests := []struct {
		model      string
		wantStatus int
		wantCode   string
		wantInMsg  []string
	}{
		{"gpt-4o", 404, "model_not_found", []string{"<provider>/<model>", "openai, groq, openai-work"}},
		{"meta-llama/llama-4-scout", 404, "model_not_found", []string{`"meta-llama"`, "openai, groq, openai-work"}},
		{"anthropic/claude", 404, "model_not_found", []string{`"anthropic"`}},
		{"openai/", 400, "invalid_model", nil},
		{"/gpt-4o", 400, "invalid_model", nil},
		{"", 400, "invalid_model", nil},
	}
	r := newTestRouter()
	for _, tt := range tests {
		t.Run(tt.model, func(t *testing.T) {
			_, apiErr := r.Resolve(tt.model)
			if apiErr == nil {
				t.Fatal("want error, got nil")
			}
			if apiErr.HTTPStatus != tt.wantStatus || apiErr.Code != tt.wantCode {
				t.Errorf("got %d %s, want %d %s", apiErr.HTTPStatus, apiErr.Code, tt.wantStatus, tt.wantCode)
			}
			if apiErr.Type != "invalid_request_error" {
				t.Errorf("Type = %q, want invalid_request_error", apiErr.Type)
			}
			if apiErr.Message == "" {
				t.Error("Message must not be empty")
			}
			for _, s := range tt.wantInMsg {
				if !strings.Contains(apiErr.Message, s) {
					t.Errorf("Message %q does not contain %q", apiErr.Message, s)
				}
			}
		})
	}
}

func TestProviders_ReturnsCopy(t *testing.T) {
	r := newTestRouter()
	ps := r.Providers()
	if len(ps) != 3 || ps[0].Code != "openai" {
		t.Fatalf("Providers = %+v", ps)
	}
	ps[0].Code = "changed"
	if r.Providers()[0].Code != "openai" {
		t.Error("changing the returned slice must not affect the router")
	}
}

func TestRouter_Concurrent(t *testing.T) {
	// Router has no locks; this catches anyone adding writes to Resolve or Providers (e.g. a cache).
	r := newTestRouter()
	models := []string{"openai/gpt-4o", "groq/meta-llama/llama-4-scout", "gpt-4o", "anthropic/claude", ""}
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			_, _ = r.Resolve(models[i%len(models)])
			_ = r.Providers()
		})
	}
	wg.Wait()
}
