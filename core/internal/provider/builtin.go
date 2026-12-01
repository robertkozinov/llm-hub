package provider

import (
	"errors"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
)

const (
	KindCloud = "cloud" // needs an API key
	KindLocal = "local" // runs on this machine, no key
)

type Spec struct {
	Code    string
	Name    string
	Kind    string
	BaseURL string
	// Zero means the general value; only providers that are known to need more set these.
	FirstByteTimeout time.Duration
	IdleTimeout      time.Duration
}

// Builtin is the list of providers that work without --base-url (ADR 11). Addresses are
// not taken from models.dev: the big providers have none there, their SDKs know them.
// llmhub serve adds and updates these rows on every start, so a new address reaches users
// without a migration.
var Builtin = []Spec{
	{Code: "openai", Name: "OpenAI", Kind: KindCloud, BaseURL: "https://api.openai.com/v1"},
	{Code: "anthropic", Name: "Anthropic", Kind: KindCloud, BaseURL: "https://api.anthropic.com/v1"},
	{Code: "google", Name: "Google", Kind: KindCloud, BaseURL: "https://generativelanguage.googleapis.com/v1beta/openai"},
	{Code: "groq", Name: "Groq", Kind: KindCloud, BaseURL: "https://api.groq.com/openai/v1"},
	{Code: "mistral", Name: "Mistral", Kind: KindCloud, BaseURL: "https://api.mistral.ai/v1"},
	{Code: "xai", Name: "xAI", Kind: KindCloud, BaseURL: "https://api.x.ai/v1"},
	{
		Code: "ollama", Name: "Ollama", Kind: KindLocal, BaseURL: "http://127.0.0.1:11434/v1",
		FirstByteTimeout: defaults.OllamaFirstByteTimeout,
		IdleTimeout:      defaults.OllamaIdleTimeout,
	},
}

func BuiltinSpec(code string) (Spec, bool) {
	for _, s := range Builtin {
		if s.Code == code {
			return s, true
		}
	}
	return Spec{}, false
}

// The code is the first part of "<code>/<model>", so it cannot contain "/".
var codeRe = regexp.MustCompile(`^[a-z0-9][a-z0-9-]*$`)

func ValidCode(code string) error {
	if code == "" {
		return errors.New("provider code is empty")
	}
	if !codeRe.MatchString(code) {
		return errors.New("provider code may contain only lowercase latin letters, digits and hyphens, and must not start with a hyphen")
	}
	return nil
}

// NormalizeBaseURL drops the trailing slash: adapters append "/chat/completions",
// and a trailing slash would give "//".
func NormalizeBaseURL(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return "", errors.New("want a URL like https://host/path")
	}
	return strings.TrimRight(raw, "/"), nil
}
