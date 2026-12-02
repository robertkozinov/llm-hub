// Package router maps "<provider>/<model>" to a provider connection (ADR 2).
// The provider is never guessed from the model name.
package router

import (
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
)

// Entry is a provider as the gateway sees it right now: the key was read from the
// store when the entry was built, not on every request (ADR 4).
type Entry struct {
	Conn   provider.Conn
	Kind   string // provider.KindCloud or provider.KindLocal
	KeyErr error  // nil: the key, if any, is in Conn; secrets.ErrNotFound: no key; other: the store failed
}

type Target struct {
	Conn  provider.Conn
	Model string // model name as the provider knows it, without the "<provider>/" prefix
}

// Router is read-only after New and safe for concurrent use. A change of providers
// builds a new Router instead of changing this one.
type Router struct {
	entries []Entry // codes are unique
}

func New(entries []Entry) *Router {
	return &Router{entries: slices.Clone(entries)}
}

func (r *Router) Entries() []Entry {
	return slices.Clone(r.entries)
}

// Resolve splits model at the first "/": the model part may contain more slashes
// ("groq/meta-llama/llama-4-scout").
func (r *Router) Resolve(model string) (Target, *llm.APIError) {
	code, name, hasSlash := strings.Cut(model, "/")
	if model == "" || (hasSlash && (code == "" || name == "")) {
		return Target{}, invalidModel(model)
	}
	if !hasSlash {
		return Target{}, notFound(fmt.Sprintf(
			"model %q not found: use the form <provider>/<model>, available providers: %s",
			model, r.codes()))
	}
	i := slices.IndexFunc(r.entries, func(e Entry) bool { return e.Conn.Code == code })
	if i < 0 {
		return Target{}, notFound(fmt.Sprintf(
			"unknown provider %q in model %q, available providers: %s",
			code, model, r.codes()))
	}
	e := r.entries[i]
	if apiErr := e.KeyError(); apiErr != nil {
		return Target{}, apiErr
	}
	return Target{Conn: e.Conn, Model: name}, nil
}

// KeyError is the answer to a request that cannot go to the provider because of its key.
// The gateway answers itself: a request without a key would only come back as 401
// and look like a wrong key.
func (e Entry) KeyError() *llm.APIError {
	switch {
	case e.KeyErr == nil:
		return nil
	case errors.Is(e.KeyErr, secrets.ErrNotFound):
		if e.Kind == provider.KindLocal {
			return nil
		}
		// 424, not 401: SDKs read 401 as a wrong gateway password.
		return &llm.APIError{
			HTTPStatus: http.StatusFailedDependency,
			Message:    fmt.Sprintf("no API key for provider %s: run llmhub keys add %s", e.Conn.Code, e.Conn.Code),
			Type:       "invalid_request_error",
			Code:       "provider_key_missing",
		}
	default:
		// The store's own error stays in the log: it says nothing useful to an API client.
		return &llm.APIError{
			HTTPStatus: http.StatusServiceUnavailable,
			Message: fmt.Sprintf("cannot read the API key of provider %s from the keychain: "+
				"unlock it or allow LLM Hub access, then retry", e.Conn.Code),
			Type: "api_error",
			Code: "secret_store_unavailable",
		}
	}
}

func (r *Router) codes() string {
	codes := make([]string, len(r.entries))
	for i, e := range r.entries {
		codes[i] = e.Conn.Code
	}
	return strings.Join(codes, ", ")
}

func invalidModel(model string) *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusBadRequest,
		Message:    fmt.Sprintf("invalid model %q: use the form <provider>/<model>", model),
		Type:       "invalid_request_error",
		Code:       "invalid_model",
	}
}

func notFound(msg string) *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusNotFound,
		Message:    msg,
		Type:       "invalid_request_error",
		Code:       "model_not_found",
	}
}
