package provider

import (
	"testing"
)

func TestValidCode(t *testing.T) {
	tests := []struct {
		code string
		ok   bool
	}{
		{"openai", true},
		{"openai-work", true},
		{"x2", true},
		{"9router", true},
		{"", false},
		{"-openai", false},
		{"OpenAI", false},
		{"open_ai", false},
		{"open/ai", false},
		{"опенаи", false},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			if err := ValidCode(tt.code); (err == nil) != tt.ok {
				t.Errorf("ValidCode(%q) = %v, want ok=%v", tt.code, err, tt.ok)
			}
		})
	}
}

func TestNormalizeBaseURL(t *testing.T) {
	tests := []struct {
		raw     string
		want    string
		wantErr bool
	}{
		{"https://api.example.com/v1", "https://api.example.com/v1", false},
		{"https://api.example.com/v1/", "https://api.example.com/v1", false},
		{"http://127.0.0.1:11434/v1", "http://127.0.0.1:11434/v1", false},
		{"", "", true},
		{"api.example.com/v1", "", true},
		{"ftp://api.example.com", "", true},
		{"https://", "", true},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := NormalizeBaseURL(tt.raw)
			if (err != nil) != tt.wantErr || got != tt.want {
				t.Errorf("NormalizeBaseURL(%q) = %q, %v; want %q, error %v", tt.raw, got, err, tt.want, tt.wantErr)
			}
		})
	}
}

func TestBuiltin(t *testing.T) {
	seen := map[string]bool{}
	for _, s := range Builtin {
		t.Run(s.Code, func(t *testing.T) {
			if err := ValidCode(s.Code); err != nil {
				t.Error(err)
			}
			if seen[s.Code] {
				t.Error("code is used twice")
			}
			seen[s.Code] = true
			if got, err := NormalizeBaseURL(s.BaseURL); err != nil || got != s.BaseURL {
				t.Errorf("BaseURL %q is not normalized: %q, %v", s.BaseURL, got, err)
			}
			if s.Kind != KindCloud && s.Kind != KindLocal {
				t.Errorf("Kind = %q", s.Kind)
			}
			if s.Name == "" {
				t.Error("Name is empty")
			}
		})
	}
	for _, code := range []string{"ollama", "lmstudio"} {
		if spec, ok := BuiltinSpec(code); !ok || spec.Kind != KindLocal {
			t.Errorf("%s = %+v, %v; want a local provider", code, spec, ok)
		}
	}
	if _, ok := BuiltinSpec("nope"); ok {
		t.Error("BuiltinSpec found a provider that is not built in")
	}
}
