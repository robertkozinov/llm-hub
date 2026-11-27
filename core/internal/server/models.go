package server

import (
	"context"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
)

const listModelsTimeout = 10 * time.Second

// models asks all providers in parallel. A failed provider is skipped and logged;
// if every provider fails, the client gets 502 with the reason for each.
func (s *server) models(w http.ResponseWriter, r *http.Request) {
	providers := s.Router.Providers()
	lists := make([][]llm.Model, len(providers))
	errs := make([]error, len(providers))

	var wg sync.WaitGroup
	for i, p := range providers {
		wg.Go(func() {
			conn, err := s.conn(p)
			if err != nil {
				errs[i] = err
				return
			}
			ctx, cancel := context.WithTimeout(r.Context(), listModelsTimeout)
			defer cancel()
			lists[i], errs[i] = s.Adapter.ListModels(ctx, conn)
		})
	}
	wg.Wait()

	data := []llm.Model{}
	var failures []string
	for i, p := range providers {
		if errs[i] != nil {
			s.Logger.Warn("list models", "provider", p.Code, "error", errs[i])
			failures = append(failures, provider.MapError(errs[i]).Message)
			continue
		}
		for _, m := range lists[i] {
			m.ID = p.Code + "/" + m.ID
			m.OwnedBy = p.Code
			data = append(data, m)
		}
	}

	if len(data) == 0 && len(failures) > 0 {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusBadGateway,
			Message:    "no provider returned models: " + strings.Join(failures, "; "),
			Type:       "api_error",
			Code:       "provider_unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, llm.ModelList{Object: "list", Data: data})
}
