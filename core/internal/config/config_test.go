package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

const validToken = "0123456789abcdef"

func TestParse_Valid(t *testing.T) {
	cfg, err := Parse([]byte(`{
		"gateway_token": "` + validToken + `",
		"providers": [
			{"code": "openai", "base_url": "https://api.openai.com/v1/", "api_key": "sk-test"},
			{"code": "ollama", "base_url": "http://127.0.0.1:11434/v1"}
		]
	}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if cfg.GatewayToken != validToken {
		t.Errorf("GatewayToken = %q", cfg.GatewayToken)
	}
	if len(cfg.Providers) != 2 {
		t.Fatalf("want 2 providers, got %d", len(cfg.Providers))
	}
	if got := cfg.Providers[0].BaseURL; got != "https://api.openai.com/v1" {
		t.Errorf("trailing slash must be removed, BaseURL = %q", got)
	}
	if cfg.Providers[0].APIKey != "sk-test" || cfg.Providers[1].APIKey != "" {
		t.Errorf("api keys: %q, %q", cfg.Providers[0].APIKey, cfg.Providers[1].APIKey)
	}
}

func TestParse_Errors(t *testing.T) {
	provider := `{"code":"openai","base_url":"https://api.openai.com/v1"}`
	withProviders := func(ps string) string {
		return `{"gateway_token":"` + validToken + `","providers":[` + ps + `]}`
	}

	tests := []struct {
		name, input, want string
	}{
		{"empty token", `{"gateway_token":"","providers":[` + provider + `]}`, "gateway_token"},
		{"short token", `{"gateway_token":"short","providers":[` + provider + `]}`, "gateway_token"},
		{"no providers", withProviders(""), "providers"},
		{"empty code", withProviders(`{"code":"","base_url":"https://x"}`), "code"},
		{"bad code", withProviders(`{"code":"Open/AI","base_url":"https://x"}`), "code"},
		{"duplicate code", withProviders(provider + "," + provider), "openai"},
		{"no scheme", withProviders(`{"code":"openai","base_url":"api.openai.com"}`), "base_url"},
		{"ftp scheme", withProviders(`{"code":"openai","base_url":"ftp://x"}`), "base_url"},
		{"unknown field", `{"gateway_tokn":"x"}`, "gateway_tokn"},
		{"not json", `{`, "config.json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.input))
			if err == nil {
				t.Fatal("want error, got nil")
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("error %q does not mention %q", err, tt.want)
			}
		})
	}
}

func TestParse_ErrorsDoNotLeakSecrets(t *testing.T) {
	input := `{"gateway_token":"` + validToken + `","providers":[
		{"code":"openai","base_url":"https://x","api_key":"sk-secret"},
		{"code":"openai","base_url":"https://x","api_key":"sk-secret"}]}`
	_, err := Parse([]byte(input))
	if err == nil {
		t.Fatal("want error for duplicate code")
	}
	if strings.Contains(err.Error(), "sk-secret") || strings.Contains(err.Error(), validToken) {
		t.Errorf("error leaks a secret: %q", err)
	}
}

func writeConfig(t *testing.T, content string, perm os.FileMode) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.json")
	if err := os.WriteFile(path, []byte(content), perm); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, perm); err != nil { // WriteFile is subject to umask
		t.Fatal(err)
	}
	return path
}

func configWith(baseURL string) string {
	return `{"gateway_token":"` + validToken + `","providers":[
		{"code":"openai","base_url":"` + baseURL + `","api_key":"sk-secret"}]}`
}

func TestLoad_MissingFileMentionsPath(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nope", "config.json")
	_, _, err := Load(path)
	if err == nil {
		t.Fatal("want error")
	}
	if !strings.Contains(err.Error(), path) {
		t.Errorf("error %q does not mention path %q", err, path)
	}
}

func TestLoad_ParseErrorMentionsPath(t *testing.T) {
	path := writeConfig(t, `{`, 0o600)
	_, _, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), path) {
		t.Errorf("error %v does not mention path %q", err, path)
	}
}

func TestLoad_WarnsOnLoosePermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("permissions are checked on Unix only")
	}
	_, warnings, err := Load(writeConfig(t, configWith("https://x"), 0o644))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 1 || !strings.Contains(warnings[0], "chmod 600") {
		t.Errorf("0644: want one warning with chmod 600, got %q", warnings)
	}

	_, warnings, err = Load(writeConfig(t, configWith("https://x"), 0o600))
	if err != nil {
		t.Fatal(err)
	}
	if len(warnings) != 0 {
		t.Errorf("0600: want no warnings, got %q", warnings)
	}
}

func TestLoad_WarnsOnPlainHTTP(t *testing.T) {
	tests := []struct {
		baseURL  string
		wantWarn bool
	}{
		{"http://api.example.com/v1", true},
		{"http://127.0.0.1:11434/v1", false},
		{"http://localhost:11434/v1", false},
		{"http://[::1]:11434/v1", false},
		{"https://api.openai.com/v1", false},
	}
	for _, tt := range tests {
		t.Run(tt.baseURL, func(t *testing.T) {
			_, warnings, err := Load(writeConfig(t, configWith(tt.baseURL), 0o600))
			if err != nil {
				t.Fatal(err)
			}
			if !tt.wantWarn {
				if len(warnings) != 0 {
					t.Errorf("want no warnings, got %q", warnings)
				}
				return
			}
			if len(warnings) != 1 {
				t.Fatalf("want one warning, got %q", warnings)
			}
			w := warnings[0]
			if !strings.Contains(w, "openai") || !strings.Contains(w, "https") {
				t.Errorf("warning must mention provider and https: %q", w)
			}
			if strings.Contains(w, "sk-secret") {
				t.Errorf("warning leaks api_key: %q", w)
			}
		})
	}
}

func TestDefaultPath(t *testing.T) {
	path, err := DefaultPath()
	if err != nil {
		t.Skipf("no user config dir: %v", err)
	}
	want := filepath.Join("llmhub", "config.json")
	if runtime.GOOS == "darwin" {
		want = filepath.Join("LLM Hub", "config.json")
	}
	if !strings.HasSuffix(path, want) {
		t.Errorf("DefaultPath = %q, want suffix %q", path, want)
	}
}
