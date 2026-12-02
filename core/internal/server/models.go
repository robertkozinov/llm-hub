package server

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"sync"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

// models asks all providers in parallel. A cloud provider without a key is skipped
// silently: it has no models until the key is added. A failed provider is skipped
// and logged; if every provider fails, the client gets 502 with the reason for each.
func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	entries := stateFrom(r.Context()).router.Entries()
	lists := make([][]llm.Model, len(entries))
	failures := make([]string, len(entries))

	var wg sync.WaitGroup
	for i, e := range entries {
		if apiErr := e.KeyError(); apiErr != nil {
			if apiErr.Code != "provider_key_missing" {
				s.Logger.Warn("provider key", "provider", e.Conn.Code, "error", e.KeyErr)
				failures[i] = fmt.Sprintf("%s: %s", e.Conn.Code, apiErr.Message)
			}
			continue
		}
		wg.Go(func() {
			ctx, cancel := context.WithTimeout(r.Context(), defaults.ListModelsTimeout)
			defer cancel()
			list, err := s.Adapter.ListModels(ctx, e.Conn)
			if err != nil {
				s.logProviderError("list models", e.Conn.Code, err)
				failures[i] = provider.MapError(err).Message
				return
			}
			lists[i] = list
		})
	}
	wg.Wait()

	data := []llm.Model{}
	var failed []string
	for i, e := range entries {
		if failures[i] != "" {
			failed = append(failed, failures[i])
			continue
		}
		for _, m := range lists[i] {
			m.ID = e.Conn.Code + "/" + m.ID
			m.OwnedBy = e.Conn.Code
			data = append(data, m)
		}
	}

	if len(data) == 0 && len(failed) > 0 {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusBadGateway,
			Message:    "no provider returned models: " + strings.Join(failed, "; "),
			Type:       "api_error",
			Code:       "provider_unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, llm.ModelList{Object: "list", Data: data})
}
