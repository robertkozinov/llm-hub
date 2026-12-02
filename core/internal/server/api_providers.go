package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// Key states in GET /api/providers.
const (
	keySet         = "set"
	keyMissing     = "missing"
	keyNotNeeded   = "not_needed"  // a local provider
	keyUnavailable = "unavailable" // the keychain did not give the key
)

type providerView struct {
	Code    string `json:"code"`
	Name    string `json:"name"`
	Kind    string `json:"kind"`
	BaseURL string `json:"base_url"`
	Builtin bool   `json:"builtin"`
	Key     string `json:"key"`
	Models  int    `json:"models"`
}

// listProviders never returns a key, only whether there is one.
func (s *Server) listProviders(w http.ResponseWriter, r *http.Request) {
	data, err := s.providerViews(r.Context())
	if err != nil {
		s.internalError(w, "list providers", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// providerViews lists the providers the gateway knows, with key states from the
// request's snapshot and model counts from the database.
func (s *Server) providerViews(ctx context.Context) ([]providerView, error) {
	providers, err := s.DB.Providers(ctx)
	if err != nil {
		return nil, err
	}
	models, err := s.DB.Models(ctx, "")
	if err != nil {
		return nil, err
	}
	counts := map[string]int{}
	for _, m := range models {
		counts[m.Provider]++
	}
	keys := map[string]string{}
	for _, e := range stateFrom(ctx).router.Entries() {
		keys[e.Conn.Code] = keyState(e.Conn.APIKey, e.Kind, e.KeyErr)
	}

	data := []providerView{}
	for _, p := range providers {
		if !visible(p) {
			continue
		}
		data = append(data, providerView{
			Code:    p.Code,
			Name:    p.Name,
			Kind:    p.Kind,
			BaseURL: p.BaseURL,
			Builtin: p.Builtin,
			Key:     keys[p.Code],
			Models:  counts[p.Code],
		})
	}
	return data, nil
}

func keyState(key, kind string, err error) string {
	switch {
	case err == nil && key != "":
		return keySet
	case err != nil && !errors.Is(err, secrets.ErrNotFound):
		return keyUnavailable
	case kind == provider.KindLocal:
		return keyNotNeeded
	default:
		return keyMissing
	}
}

type addProviderRequest struct {
	Code    string `json:"code"`
	BaseURL string `json:"base_url"`
	APIKey  string `json:"api_key"`
	NoCheck bool   `json:"no_check"` // save without asking the provider; models come with models sync
}

// addProvider adds a key, or replaces it (ADR 11). The key is checked first with the
// provider's model list, which also gives the models. Then: the keychain, then a short
// database transaction, never a transaction around the keychain: it may show an access
// prompt, and a write lock held all that time would stop the gateway.
func (s *Server) addProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req addProviderRequest
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	p, apiErr := s.planProvider(ctx, req)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}

	var models []store.Model // nil: leave the models as they are
	if !req.NoCheck {
		list, apiErr := s.checkKey(ctx, p, req.APIKey)
		if apiErr != nil {
			writeError(w, apiErr)
			return
		}
		models = []store.Model{}
		for _, m := range list {
			models = append(models, store.Model{Name: m.ID})
		}
	}

	err := s.change(ctx, func() error {
		if err := s.Secrets.Set(p.KeychainRef, req.APIKey); err != nil {
			return &keychainError{err}
		}
		if err := s.DB.SaveProvider(ctx, p, models); err != nil {
			// A stray key would do no harm, but the user asked for nothing to be saved.
			if derr := s.Secrets.Delete(p.KeychainRef); derr != nil && !errors.Is(derr, secrets.ErrNotFound) {
				s.Logger.Warn("take back provider key", "provider", p.Code, "error", derr)
			}
			return err
		}
		return nil
	})
	if err != nil {
		s.changeFailed(w, "add provider", p.Code, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"code": p.Code, "models": len(models)})
}

// planProvider validates the request and returns the row to save.
func (s *Server) planProvider(ctx context.Context, req addProviderRequest) (store.Provider, *llm.APIError) {
	if err := provider.ValidCode(req.Code); err != nil {
		return store.Provider{}, badRequest("invalid_provider_code", fmt.Sprintf("provider %q: %v", req.Code, err))
	}
	if req.APIKey == "" {
		return store.Provider{}, badRequest("api_key_required", "the API key is empty")
	}
	existing, err := s.DB.Provider(ctx, req.Code)
	found := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Logger.Error("add provider", "error", err)
		return store.Provider{}, internalError()
	}

	if spec, builtin := provider.BuiltinSpec(req.Code); builtin {
		if req.BaseURL != "" {
			return store.Provider{}, badRequest("base_url_not_allowed",
				fmt.Sprintf("%s is a built-in provider with a fixed address, drop --base-url", req.Code))
		}
		if spec.Kind == provider.KindLocal {
			return store.Provider{}, localKeyError(req.Code)
		}
		if !found { // serve adds built-in providers on start; this is only a safety net
			existing = store.Provider{Code: spec.Code, Name: spec.Name, Kind: spec.Kind, BaseURL: spec.BaseURL}
		}
		existing.KeychainRef = req.Code
		return existing, nil
	}

	p := existing
	if !found {
		p = store.Provider{Code: req.Code, Name: req.Code}
	}
	switch {
	case req.BaseURL != "":
		baseURL, err := provider.NormalizeBaseURL(req.BaseURL)
		if err != nil {
			return store.Provider{}, badRequest("invalid_base_url", fmt.Sprintf("base_url %q: %v", req.BaseURL, err))
		}
		p.BaseURL = baseURL
	case !found:
		return store.Provider{}, badRequest("base_url_required",
			fmt.Sprintf("%s is not a built-in provider: pass its address with --base-url", req.Code))
	}
	// A custom provider is added with a key, so it is a cloud one (ADR 11).
	p.Kind = provider.KindCloud
	p.KeychainRef = req.Code
	return p, nil
}

// checkKey asks the provider for its models with the key. The provider's error text
// may quote the key, so the key is cut out of anything that goes back to the client.
func (s *Server) checkKey(ctx context.Context, p store.Provider, key string) ([]llm.Model, *llm.APIError) {
	ctx, cancel := context.WithTimeout(ctx, defaults.ListModelsTimeout)
	defer cancel()
	list, err := s.Adapter.ListModels(ctx, provider.Conn{Code: p.Code, BaseURL: p.BaseURL, APIKey: key})
	if err == nil {
		return list, nil
	}
	s.logProviderError("check provider key", p.Code, err)
	var up *provider.UpstreamError
	if errors.As(err, &up) && (up.Status == http.StatusUnauthorized || up.Status == http.StatusForbidden) {
		return nil, badRequest("provider_key_rejected",
			fmt.Sprintf("%s rejected the API key: check it and try again", p.Code))
	}
	apiErr := provider.MapError(err)
	apiErr.Message = strings.ReplaceAll(apiErr.Message, key, "[key]")
	return nil, apiErr
}

func (s *Server) removeProvider(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	code := r.PathValue("code")
	p, err := s.DB.Provider(ctx, code)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusNotFound,
			Message:    fmt.Sprintf("unknown provider %q", code),
			Type:       "invalid_request_error",
			Code:       "provider_not_found",
		})
		return
	}
	if err != nil {
		s.internalError(w, "remove provider", err)
		return
	}
	if p.Builtin && p.Kind == provider.KindLocal {
		writeError(w, localKeyError(code))
		return
	}

	// The key goes first: if the database write then fails, the key is already gone,
	// requests get "no key", and a second remove finishes the job (ADR 11).
	err = s.change(ctx, func() error {
		if p.KeychainRef != "" {
			if err := s.Secrets.Delete(p.KeychainRef); err != nil && !errors.Is(err, secrets.ErrNotFound) {
				return &keychainError{err}
			}
		}
		return s.DB.RemoveProvider(ctx, code)
	})
	if err != nil {
		s.changeFailed(w, "remove provider", code, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// visible is false for a custom provider that was removed but kept in the database
// for the history of its models (ADR 11): it was added with a key and has none now.
func visible(p store.Provider) bool {
	removed := !p.Builtin && p.Kind == provider.KindCloud && p.KeychainRef == ""
	return p.Enabled && !removed
}

type keychainError struct{ err error }

func (e *keychainError) Error() string { return e.err.Error() }
func (e *keychainError) Unwrap() error { return e.err }

// changeFailed answers a failed change. The keychain's own error goes to the log only.
func (s *Server) changeFailed(w http.ResponseWriter, op, code string, err error) {
	var kerr *keychainError
	if errors.As(err, &kerr) {
		s.Logger.Warn(op, "provider", code, "error", err)
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusServiceUnavailable,
			Message:    "the keychain refused: unlock it or allow LLM Hub access, then try again",
			Type:       "api_error",
			Code:       "secret_store_unavailable",
		})
		return
	}
	s.internalError(w, op, err)
}

func (s *Server) internalError(w http.ResponseWriter, op string, err error) {
	s.Logger.Error(op, "error", err)
	writeError(w, internalError())
}

// localKeyError tells the user there is nothing to do: keys add adds a key, not a
// provider, and a local provider works without one.
func localKeyError(code string) *llm.APIError {
	return badRequest("provider_key_not_needed",
		fmt.Sprintf("%s is a local provider and needs no key — it's already available as %s/<model>", code, code))
}

func badRequest(code, msg string) *llm.APIError {
	return &llm.APIError{HTTPStatus: http.StatusBadRequest, Message: msg, Type: "invalid_request_error", Code: code}
}
