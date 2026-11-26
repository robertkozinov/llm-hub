// Package router maps "<provider>/<model>" to a configured provider (ADR 2).
// The provider is never guessed from the model name.
package router

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/config"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

type Target struct {
	Provider config.Provider
	Model    string // model name as the provider knows it, without the "<provider>/" prefix
}

// Router is read-only after New and safe for concurrent use.
type Router struct {
	providers []config.Provider // config order, for stable error messages; codes are unique (config.Parse)
}

func New(providers []config.Provider) *Router {
	return &Router{providers: slices.Clone(providers)}
}

func (r *Router) Providers() []config.Provider {
	return slices.Clone(r.providers)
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
	i := slices.IndexFunc(r.providers, func(p config.Provider) bool { return p.Code == code })
	if i < 0 {
		return Target{}, notFound(fmt.Sprintf(
			"unknown provider %q in model %q, available providers: %s",
			code, model, r.codes()))
	}
	return Target{Provider: r.providers[i], Model: name}, nil
}

func (r *Router) codes() string {
	codes := make([]string, len(r.providers))
	for i, p := range r.providers {
		codes[i] = p.Code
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
