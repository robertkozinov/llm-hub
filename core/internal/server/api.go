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
	PID     int    `json:"pid"`
	DataDir string `json:"data_dir"`
}

func (s *Server) status(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, statusResponse{PID: os.Getpid(), DataDir: s.DataDir})
}
