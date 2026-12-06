package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type localModelView struct {
	ID           int64    `json:"id"`
	HFRepo       string   `json:"hf_repo"`
	Quantization *string  `json:"quantization"`
	Model        string   `json:"model"` // "ollama/<name>", as /v1 takes it
	Status       string   `json:"status"`
	Progress     *float64 `json:"progress"`
	SizeBytes    *int64   `json:"size_bytes"`
	Error        *string  `json:"error"`
}

func localModelViewOf(m store.LocalModel) localModelView {
	return localModelView{
		ID:           m.ID,
		HFRepo:       m.HFRepo,
		Quantization: nullable(m.Quantization),
		Model:        store.OllamaProvider + "/" + m.OllamaName,
		Status:       m.Status,
		Progress:     m.Progress,
		SizeBytes:    m.SizeBytes,
		Error:        nullable(m.Error),
	}
}

func (s *Server) listLocalModels(w http.ResponseWriter, r *http.Request) {
	models, err := s.DB.LocalModels(r.Context())
	if err != nil {
		s.internalError(w, "list local models", err)
		return
	}
	data := []localModelView{}
	for _, m := range models {
		data = append(data, localModelViewOf(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) searchLocalModels(w http.ResponseWriter, r *http.Request) {
	c, err := s.integrations()
	if err != nil {
		s.integrationsFailed(w, "search local models", err)
		return
	}
	data, err := c.SearchModels(r.Context(), r.URL.Query().Get("query"))
	if err != nil {
		s.integrationsFailed(w, "search local models", err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// pullLocalModel records the model and starts the download: the service reports
// progress to POST /internal/local-models/status. The same model again is answered
// as it is, unless it failed: then it is pulled again.
func (s *Server) pullLocalModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req struct {
		HFRepo       string `json:"hf_repo"`
		Quantization string `json:"quantization"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	if owner, name, ok := strings.Cut(req.HFRepo, "/"); !ok || owner == "" || name == "" {
		writeError(w, invalidParam("hf_repo", "hf_repo %q: want a Hugging Face repository like org/name", req.HFRepo))
		return
	}
	name := ollamaName(req.HFRepo, req.Quantization)
	m, started, err := s.DB.StartLocalModel(ctx, req.HFRepo, req.Quantization, name)
	if err != nil {
		s.internalError(w, "pull local model", err)
		return
	}
	if !started {
		writeJSON(w, http.StatusOK, localModelViewOf(m))
		return
	}
	c, err := s.integrations()
	if err == nil {
		err = c.PullModel(ctx, req.HFRepo, req.Quantization, name)
	}
	if err != nil {
		// The model stays in the list in error, and the next POST pulls it again.
		m.Status, m.Error = store.LocalError, err.Error()
		if err := s.DB.ReportLocalModel(context.WithoutCancel(ctx), m); err != nil {
			s.Logger.Warn("save local model error", "hf_repo", req.HFRepo, "error", err)
		}
		s.integrationsFailed(w, "pull local model", err)
		return
	}
	writeJSON(w, http.StatusAccepted, localModelViewOf(m))
}

// ollamaName is the name Ollama gives a model it pulls from Hugging Face itself, so
// the core knows it before the download ends. Without a quantization Ollama picks
// the repository's default.
func ollamaName(hfRepo, quantization string) string {
	if quantization == "" {
		return "hf.co/" + hfRepo
	}
	return "hf.co/" + hfRepo + ":" + quantization
}

// removeLocalModel deletes the model from Ollama, then the row. A model Ollama does
// not have (a failed download) is removed all the same.
func (s *Server) removeLocalModel(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	idText := r.PathValue("id")
	notFound := notFoundError("local_model_not_found", "no local model with id %s", idText)
	id, err := strconv.ParseInt(idText, 10, 64)
	if err != nil {
		writeError(w, notFound)
		return
	}
	m, err := s.DB.LocalModel(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, notFound)
		return
	}
	if err != nil {
		s.internalError(w, "remove local model", err)
		return
	}
	c, err := s.integrations()
	if err == nil {
		err = c.DeleteModel(ctx, m.OllamaName)
	}
	var apiErr *llm.APIError
	if err != nil && !(errors.As(err, &apiErr) && apiErr.HTTPStatus == http.StatusNotFound) {
		s.integrationsFailed(w, "remove local model", err)
		return
	}
	if err := s.DB.RemoveLocalModel(ctx, id); err != nil {
		if errors.Is(err, store.ErrNotFound) {
			writeError(w, notFound)
			return
		}
		s.internalError(w, "remove local model", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// localModelStatus is POST /internal/local-models/status from the service.
func (s *Server) localModelStatus(w http.ResponseWriter, r *http.Request) {
	var req struct {
		HFRepo       string   `json:"hf_repo"`
		Quantization string   `json:"quantization"`
		OllamaName   string   `json:"ollama_name"`
		Status       string   `json:"status"`
		Progress     *float64 `json:"progress"`
		SizeBytes    *int64   `json:"size_bytes"`
		Error        string   `json:"error"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	var apiErr *llm.APIError
	switch {
	case req.HFRepo == "":
		apiErr = invalidParam("hf_repo", "hf_repo is empty")
	case req.OllamaName == "":
		apiErr = invalidParam("ollama_name", "ollama_name is empty")
	case req.Status != store.LocalDownloading && req.Status != store.LocalReady && req.Status != store.LocalError:
		apiErr = invalidParam("status", "status must be downloading, ready or error")
	case req.Progress != nil && (*req.Progress < 0 || *req.Progress > 1):
		apiErr = invalidParam("progress", "progress must be from 0 to 1")
	}
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}
	err := s.DB.ReportLocalModel(r.Context(), store.LocalModel{
		HFRepo:       req.HFRepo,
		Quantization: req.Quantization,
		OllamaName:   req.OllamaName,
		Status:       req.Status,
		Progress:     req.Progress,
		SizeBytes:    req.SizeBytes,
		Error:        req.Error,
	})
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, notFoundError("local_model_not_found",
			"no local model %s %s: it was deleted, or never asked for", req.HFRepo, req.Quantization))
		return
	}
	if err != nil {
		s.internalError(w, "save local model status", fmt.Errorf("%s: %w", req.HFRepo, err))
		return
	}
	// Ollama knows the model's context and abilities now (ADR 5).
	if req.Status == store.LocalReady {
		s.background(func(ctx context.Context) { s.SyncLocal(ctx) })
	}
	w.WriteHeader(http.StatusNoContent)
}
