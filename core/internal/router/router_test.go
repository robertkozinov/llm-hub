package router

import (
	"errors"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
)

func entry(code, kind, key string, keyErr error) Entry {
	return Entry{
		Conn:   provider.Conn{Code: code, BaseURL: "https://" + code + ".example/v1", APIKey: key},
		Kind:   kind,
		KeyErr: keyErr,
	}
}

func newTestRouter() *Router {
	return New([]Entry{
		entry("openai", provider.KindCloud, "sk-openai", nil),
		entry("groq", provider.KindCloud, "gsk-groq", nil),
		entry("openai-work", provider.KindCloud, "sk-work", nil),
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
			if got.Conn.Code != tt.wantProvider || got.Model != tt.wantModel {
				t.Errorf("got %s / %s, want %s / %s", got.Conn.Code, got.Model, tt.wantProvider, tt.wantModel)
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

// A missing key is answered by the gateway itself, without a request to the provider.
func TestResolve_Keys(t *testing.T) {
	storeDown := errors.New("keychain: read openai: exit status 51")
	tests := []struct {
		name       string
		entry      Entry
		wantStatus int // 0: resolved
		wantCode   string
		wantInMsg  string
	}{
		{"cloud with a key", entry("openai", provider.KindCloud, "sk", nil), 0, "", ""},
		{"local without a key", entry("ollama", provider.KindLocal, "", secrets.ErrNotFound), 0, "", ""},
		{"cloud without a key", entry("openai", provider.KindCloud, "", secrets.ErrNotFound),
			http.StatusFailedDependency, "provider_key_missing", "llmhub keys add openai"},
		{"keychain failed", entry("openai", provider.KindCloud, "", storeDown),
			http.StatusServiceUnavailable, "secret_store_unavailable", "openai"},
		{"keychain failed for a local provider", entry("ollama", provider.KindLocal, "", storeDown),
			http.StatusServiceUnavailable, "secret_store_unavailable", "ollama"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			code := tt.entry.Conn.Code
			got, apiErr := New([]Entry{tt.entry}).Resolve(code + "/m")
			if tt.wantStatus == 0 {
				if apiErr != nil {
					t.Fatalf("unexpected error: %v", apiErr)
				}
				if got.Conn != tt.entry.Conn || got.Model != "m" {
					t.Errorf("got %+v", got)
				}
				return
			}
			if apiErr == nil {
				t.Fatal("want error, got nil")
			}
			if apiErr.HTTPStatus != tt.wantStatus || apiErr.Code != tt.wantCode {
				t.Errorf("got %d %s, want %d %s", apiErr.HTTPStatus, apiErr.Code, tt.wantStatus, tt.wantCode)
			}
			if !strings.Contains(apiErr.Message, tt.wantInMsg) {
				t.Errorf("Message %q does not contain %q", apiErr.Message, tt.wantInMsg)
			}
			if strings.Contains(apiErr.Message, "exit status") {
				t.Errorf("Message %q leaks keychain details; they go to the log", apiErr.Message)
			}
		})
	}
}

func TestEntries_ReturnsCopy(t *testing.T) {
	r := newTestRouter()
	es := r.Entries()
	if len(es) != 3 || es[0].Conn.Code != "openai" {
		t.Fatalf("Entries = %+v", es)
	}
	es[0].Conn.Code = "changed"
	if r.Entries()[0].Conn.Code != "openai" {
		t.Error("changing the returned slice must not affect the router")
	}
}

func TestRouter_Concurrent(t *testing.T) {
	// Router has no locks; this catches anyone adding writes to Resolve or Entries (e.g. a cache).
	r := newTestRouter()
	models := []string{"openai/gpt-4o", "groq/meta-llama/llama-4-scout", "gpt-4o", "anthropic/claude", ""}
	var wg sync.WaitGroup
	for i := range 50 {
		wg.Go(func() {
			_, _ = r.Resolve(models[i%len(models)])
			_ = r.Entries()
		})
	}
	wg.Wait()
}
