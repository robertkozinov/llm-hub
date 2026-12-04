package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// Requests of our own CLI and GUI are small; a bigger body is a mistake.
const maxAPIBodyBytes = 64 << 10

// routeAPI adds the routes of our CLI and GUI (ADR 11). auth lets only the service password in.
func (s *Server) routeAPI(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/status", s.status)
	mux.HandleFunc("GET /api/providers", s.listProviders)
	mux.HandleFunc("POST /api/providers", s.addProvider)
	mux.HandleFunc("DELETE /api/providers/{code}", s.removeProvider)
	mux.HandleFunc("GET /api/tokens", s.listTokens)
	mux.HandleFunc("POST /api/tokens", s.addToken)
	mux.HandleFunc("DELETE /api/tokens/{name}", s.removeToken)
	mux.HandleFunc("GET /api/models", s.listModels)
	mux.HandleFunc("POST /api/models/sync", s.syncModels)
	mux.HandleFunc("GET /api/log", s.listLog)
	mux.HandleFunc("GET /api/log/summary", s.logSummary)

	mux.HandleFunc("GET /api/conversations", s.listConversations)
	mux.HandleFunc("POST /api/conversations", s.addConversation)
	mux.HandleFunc("GET /api/conversations/{id}", s.getConversation)
	mux.HandleFunc("PATCH /api/conversations/{id}", s.updateConversation)
	mux.HandleFunc("DELETE /api/conversations/{id}", s.deleteConversation)
	mux.HandleFunc("GET /api/skills", s.listSkills)
	mux.HandleFunc("POST /api/skills", s.addSkill)
	mux.HandleFunc("PATCH /api/skills/{id}", s.updateSkill)
	mux.HandleFunc("DELETE /api/skills/{id}", s.deleteSkill)
}

func readJSON(w http.ResponseWriter, r *http.Request, v any) *llm.APIError {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxAPIBodyBytes))
	dec.DisallowUnknownFields() // our own clients: a typo in a field name should fail loudly
	if err := dec.Decode(v); err != nil {
		var tooBig *http.MaxBytesError
		if errors.As(err, &tooBig) {
			return &llm.APIError{HTTPStatus: http.StatusRequestEntityTooLarge, Message: "request body is too large",
				Type: "invalid_request_error", Code: "request_too_large"}
		}
		return badRequest("invalid_json", fmt.Sprintf("invalid JSON body: %v", err))
	}
	return nil
}

type statusResponse struct {
	PID        int            `json:"pid"`
	DataDir    string         `json:"data_dir"`
	Providers  []providerView `json:"providers"`
	RequestLog requestLogView `json:"request_log"`
}

type requestLogView struct {
	// Dropped counts entries lost since serve started: the queue to the database was
	// full or the database refused them.
	Dropped uint64 `json:"dropped"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	providers, err := s.providerViews(r.Context())
	if err != nil {
		s.internalError(w, "status", err)
		return
	}
	writeJSON(w, http.StatusOK, statusResponse{
		PID:        os.Getpid(),
		DataDir:    s.DataDir,
		Providers:  providers,
		RequestLog: requestLogView{Dropped: s.log.Dropped()},
	})
}
