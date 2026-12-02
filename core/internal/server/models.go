package server

import (
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// models answers from the database, not from the providers: it is fast, works offline,
// and lists chat models only (ADR 5). The list is filled by keys add, models sync and,
// for local providers, the start of serve. A provider that cannot be used now (no key,
// keychain refused) is left out.
func (s *Server) models(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	usable := map[string]bool{}
	for _, e := range stateFrom(ctx).router.Entries() {
		usable[e.Conn.Code] = e.KeyError() == nil
	}
	models, err := s.DB.Models(ctx, "")
	if err != nil {
		s.internalError(w, "list models", err)
		return
	}
	data := []llm.Model{}
	for _, m := range models {
		if usable[m.Provider] {
			data = append(data, llm.Model{ID: m.Provider + "/" + m.Name, Object: "model", OwnedBy: m.Provider})
		}
	}
	writeJSON(w, http.StatusOK, llm.ModelList{Object: "list", Data: data})
}
