package catalog

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func testCatalog(t *testing.T) *Catalog {
	t.Helper()
	data, err := os.ReadFile("testdata/api.json")
	if err != nil {
		t.Fatal(err)
	}
	c, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func TestLookup(t *testing.T) {
	c := testCatalog(t)
	tests := []struct {
		name     string
		provider string
		model    string
		found    bool
	}{
		{"exact", "openai", "gpt-4o", true},
		{"Google lists models with a prefix", "google", "models/gemini-2.5-flash", true},
		{"a custom provider with a models.dev code", "deepseek", "deepseek-chat", true},
		// A proxy may rename a model or add its own margin: no lookup by name across providers.
		{"same model at a proxy", "myproxy", "gpt-4o", false},
		{"unknown model", "openai", "gpt-9", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if _, ok := c.Lookup(tt.provider, tt.model); ok != tt.found {
				t.Errorf("Lookup(%s, %s) found = %v, want %v", tt.provider, tt.model, ok, tt.found)
			}
		})
	}

	info, _ := c.Lookup("openai", "gpt-4o")
	if info.Name != "GPT-4o" || *info.Context != 128000 || *info.Output != 16384 ||
		*info.InputPrice != 2.5 || *info.OutputPrice != 10 || *info.CacheReadPrice != 1.25 ||
		!*info.ToolCall || *info.Reasoning || !*info.Attachment || !info.Chat || info.Deprecated {
		t.Errorf("gpt-4o = %+v", info)
	}
	if mini, _ := c.Lookup("openai", "gpt-4o-mini"); !mini.Deprecated || mini.InputPrice != nil {
		t.Errorf("gpt-4o-mini = %+v, want deprecated with an unknown price", mini)
	}
}

func TestIsChat(t *testing.T) {
	c := testCatalog(t)
	tests := []struct {
		provider string
		model    string
		want     bool
	}{
		{"openai", "gpt-4o", true},
		{"openai", "text-embedding-3-small", false}, // from the catalog
		// Not in the catalog: by name.
		{"openai", "text-embedding-ada-002", false},
		{"openai", "whisper-1", false},
		{"openai", "tts-1-hd", false},
		{"openai", "dall-e-3", false},
		{"openai", "omni-moderation-latest", false},
		{"openai", "gpt-image-1", false},
		{"groq", "llama-3.3-70b-versatile", true},
		{"myproxy", "some-new-model", true},
	}
	for _, tt := range tests {
		t.Run(tt.provider+"/"+tt.model, func(t *testing.T) {
			if got := c.IsChat(tt.provider, tt.model); got != tt.want {
				t.Errorf("IsChat = %v, want %v", got, tt.want)
			}
		})
	}
}

// Trim keeps every provider (a custom provider with a models.dev code gets prices)
// and only the fields the gateway uses, one model per line.
func TestTrim(t *testing.T) {
	full, err := os.ReadFile("testdata/api.json")
	if err != nil {
		t.Fatal(err)
	}
	trimmed, err := Trim(full)
	if err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"description", "experimental", "family", "temperature", `"npm"`, `"input":["text"`} {
		if bytes.Contains(trimmed, []byte(gone)) {
			t.Errorf("trimmed copy still has %s:\n%s", gone, trimmed)
		}
	}
	if n := strings.Count(string(trimmed), "\n"); n < 5 {
		t.Errorf("want one model per line, got %d lines:\n%s", n, trimmed)
	}
	c, err := Parse(trimmed)
	if err != nil {
		t.Fatal(err)
	}
	full1, _ := testCatalog(t).Lookup("openai", "gpt-4o")
	trim1, ok := c.Lookup("openai", "gpt-4o")
	if !ok || *trim1.InputPrice != *full1.InputPrice || trim1.Chat != full1.Chat {
		t.Errorf("after Trim gpt-4o = %+v, want %+v", trim1, full1)
	}
	if _, ok := c.Lookup("deepseek", "deepseek-chat"); !ok {
		t.Error("Trim dropped a provider")
	}
	if again, _ := Trim(trimmed); !bytes.Equal(again, trimmed) {
		t.Error("Trim of a trimmed copy changes it: the generated file would churn")
	}
}

func TestLoad(t *testing.T) {
	good, _ := Trim([]byte(`{"only-downloaded":{"models":{"m":{"name":"M"}}}}`))
	tests := []struct {
		name       string
		downloaded []byte // nil: no downloaded copy
		wantProv   string // a provider found only in the copy that should be used
	}{
		{"no downloaded copy: the embedded one", nil, "openai"},
		{"a downloaded copy wins", good, "only-downloaded"},
		{"a broken downloaded copy is ignored", []byte(`{"openai":`), "openai"},
		{"an empty downloaded copy is ignored", []byte(`{}`), "openai"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if tt.downloaded != nil {
				os.WriteFile(filepath.Join(dir, FileName), tt.downloaded, 0o600)
			}
			c, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(c.providers) == 0 {
				t.Fatal("empty catalog")
			}
			if _, ok := c.providers[tt.wantProv]; !ok {
				t.Errorf("provider %s missing", tt.wantProv)
			}
		})
	}
}

// The embedded copy must know the built-in cloud providers by the codes the gateway uses.
func TestEmbedded(t *testing.T) {
	c, err := Parse(embedded)
	if err != nil {
		t.Fatal(err)
	}
	for _, code := range []string{"openai", "anthropic", "google", "groq", "mistral", "xai"} {
		if len(c.providers[code]) == 0 {
			t.Errorf("no models for %s", code)
		}
	}
}

func mustRead(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
