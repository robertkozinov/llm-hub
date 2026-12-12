package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"sync"
	"syscall"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type modelView struct {
	ID             string   `json:"id"` // "<provider>/<model>", as /v1 takes it
	Provider       string   `json:"provider"`
	Name           string   `json:"name"`
	DisplayName    string   `json:"display_name,omitempty"`
	ContextLength  *int64   `json:"context_length"`
	MaxOutput      *int64   `json:"max_output"`
	InputPrice     *float64 `json:"input_price"` // USD per 1M tokens; null: unknown
	OutputPrice    *float64 `json:"output_price"`
	CacheReadPrice *float64 `json:"cache_read_price"`
	ToolCall       *bool    `json:"tool_call"`
	Reasoning      *bool    `json:"reasoning"`
	Attachment     *bool    `json:"attachment"`
	Deprecated     bool     `json:"deprecated"`
	Favorite       bool     `json:"favorite"`
}

func (s *Server) listModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.DB.Models(r.Context(), r.URL.Query().Get("provider"))
	if err != nil {
		s.internalError(w, "list models", err)
		return
	}
	data := []modelView{}
	for _, m := range models {
		data = append(data, modelView{
			ID:             m.Provider + "/" + m.Name,
			Provider:       m.Provider,
			Name:           m.Name,
			DisplayName:    m.DisplayName,
			ContextLength:  m.ContextLength,
			MaxOutput:      m.MaxOutput,
			InputPrice:     m.InputPrice,
			OutputPrice:    m.OutputPrice,
			CacheReadPrice: m.CacheReadPrice,
			ToolCall:       m.ToolCall,
			Reasoning:      m.Reasoning,
			Attachment:     m.Attachment,
			Deprecated:     m.Deprecated,
			Favorite:       m.Favorite,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

type catalogResult struct {
	Updated bool   `json:"updated"`
	Warning string `json:"warning,omitempty"`
}

type providerSync struct {
	Code   string `json:"code"`
	Models int    `json:"models"`
	Error  string `json:"error,omitempty"`
}

// syncModels refreshes the catalog, then the model lists of the providers that can be
// asked now. A provider that fails keeps the models it had and does not stop the others.
func (s *Server) syncModels(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		Provider string `json:"provider"` // empty: all providers
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	entries := stateFrom(ctx).router.Entries()
	if req.Provider != "" {
		entries = filterEntries(entries, func(e router.Entry) bool { return e.Conn.Code == req.Provider })
		if len(entries) == 0 {
			writeError(w, &llm.APIError{
				HTTPStatus: http.StatusNotFound,
				Message:    fmt.Sprintf("unknown provider %q", req.Provider),
				Type:       "invalid_request_error",
				Code:       "provider_not_found",
			})
			return
		}
	}

	var cat catalogResult
	if s.UpdateCatalog != nil {
		if fresh, err := s.UpdateCatalog(ctx); err != nil {
			cat.Warning = fmt.Sprintf("the model catalog was not updated, the copy at hand is used: %v", err)
		} else {
			s.catalog.Store(fresh)
			cat.Updated = true
		}
	}
	results, err := s.syncEntries(ctx, entries, req.Provider != "")
	if err != nil {
		s.internalError(w, "models sync", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"catalog": cat, "providers": results})
}

// SyncLocal refreshes the models of local providers: models appear in Ollama after
// ollama pull, so serve calls this on start. A local runtime that is not running is
// only logged.
func (s *Server) SyncLocal(ctx context.Context) {
	entries := filterEntries(s.state.Load().router.Entries(), func(e router.Entry) bool {
		return e.Kind == provider.KindLocal
	})
	results, err := s.syncEntries(ctx, entries, false)
	if err != nil {
		s.Logger.Warn("sync local models", "error", err)
		return
	}
	for _, r := range results {
		if r.Error == "" {
			s.Logger.Info("local models", "provider", r.Code, "models", r.Models)
		}
	}
}

// syncEntries asks the providers in parallel, outside the write lock, then writes all
// lists in one change. A provider without a usable key is skipped, or reported when
// it was asked for by name.
func (s *Server) syncEntries(ctx context.Context, entries []router.Entry, named bool) ([]providerSync, error) {
	results := make([]providerSync, len(entries))
	lists := make([][]store.Model, len(entries))
	skip := make([]bool, len(entries))
	var wg sync.WaitGroup
	for i, e := range entries {
		results[i].Code = e.Conn.Code
		if apiErr := e.KeyError(); apiErr != nil {
			results[i].Error = apiErr.Message
			skip[i] = !named
			continue
		}
		wg.Go(func() {
			models, err := s.fetchModels(ctx, e)
			if err != nil && e.Kind == provider.KindLocal && errors.Is(err, syscall.ECONNREFUSED) {
				// Ollama or LM Studio is simply not started: normal, not worth a warning.
				s.Logger.Info("local provider is not running, its models were not refreshed", "provider", e.Conn.Code)
				results[i].Error = e.Conn.Code + " is not running"
				return
			}
			if err != nil {
				s.logProviderError("models sync", e.Conn.Code, err)
				results[i].Error = provider.MapError(err).Message
				return
			}
			lists[i] = models
			results[i].Models = len(models)
		})
	}
	wg.Wait()

	err := s.change(ctx, func() error {
		for i, r := range results {
			if r.Error == "" {
				if err := s.DB.SyncModels(ctx, r.Code, lists[i]); err != nil {
					return err
				}
			}
		}
		return nil
	})
	out := []providerSync{}
	for i, r := range results {
		if !skip[i] {
			out = append(out, r)
		}
	}
	return out, err
}

// ollamaShower is the adapter's access to Ollama's own API.
type ollamaShower interface {
	OllamaShow(ctx context.Context, c provider.Conn, model string) (provider.ModelDetails, error)
}

func (s *Server) fetchModels(ctx context.Context, e router.Entry) ([]store.Model, error) {
	listCtx, cancel := context.WithTimeout(ctx, defaults.ListModelsTimeout)
	defer cancel()
	list, err := s.Adapter.ListModels(listCtx, e.Conn)
	if err != nil {
		return nil, err
	}
	if shower, ok := s.Adapter.(ollamaShower); ok && e.Conn.Code == "ollama" {
		return s.ollamaModels(ctx, shower, e.Conn, list), nil
	}
	return s.annotate(e.Conn.Code, list), nil
}

// annotate keeps chat models and marks them from the catalog, under the provider's own code only.
func (s *Server) annotate(code string, list []llm.Model) []store.Model {
	cat := s.catalog.Load()
	models := []store.Model{}
	for _, m := range list {
		if !cat.IsChat(code, m.ID) {
			continue
		}
		sm := store.Model{Name: m.ID, Kind: "chat"}
		if info, ok := cat.Lookup(code, m.ID); ok {
			sm.DisplayName = info.Name
			sm.ContextLength = info.Context
			sm.MaxOutput = info.Output
			sm.InputPrice = info.InputPrice
			sm.OutputPrice = info.OutputPrice
			sm.CacheReadPrice = info.CacheReadPrice
			sm.ToolCall = info.ToolCall
			sm.Reasoning = info.Reasoning
			sm.Attachment = info.Attachment
			sm.Deprecated = info.Deprecated
		}
		models = append(models, sm)
	}
	return models
}

// ollamaModels asks Ollama about each model (ADR 5). A model it cannot describe is
// kept by name; a local model has no price.
func (s *Server) ollamaModels(ctx context.Context, shower ollamaShower, c provider.Conn, list []llm.Model) []store.Model {
	cat := s.catalog.Load()
	models := []store.Model{}
	for _, m := range list {
		showCtx, cancel := context.WithTimeout(ctx, defaults.ListModelsTimeout)
		d, err := shower.OllamaShow(showCtx, c, m.ID)
		cancel()
		if err != nil {
			if cat.IsChat(c.Code, m.ID) {
				models = append(models, store.Model{Name: m.ID, Kind: "chat"})
			}
			continue
		}
		if d.Chat {
			models = append(models, store.Model{
				Name:          m.ID,
				Kind:          "chat",
				ContextLength: d.Context,
				ToolCall:      d.ToolCall,
				Reasoning:     d.Reasoning,
				Attachment:    d.Attachment,
			})
		}
	}
	return models
}

func filterEntries(entries []router.Entry, keep func(router.Entry) bool) []router.Entry {
	var out []router.Entry
	for _, e := range entries {
		if keep(e) {
			out = append(out, e)
		}
	}
	return out
}
