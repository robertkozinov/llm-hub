package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/integrations"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// routeIntegrations adds the routes of the MCP and local model screens and the routes
// the integrations service writes through (ADR 9). auth lets only the service password in.
func (s *Server) routeIntegrations(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/mcp/catalog", s.listCatalog)
	mux.HandleFunc("POST /api/mcp/catalog/refresh", s.refreshCatalog)
	mux.HandleFunc("GET /api/mcp/servers", s.listMCPServers)
	mux.HandleFunc("POST /api/mcp/servers", s.addMCPServer)
	mux.HandleFunc("PATCH /api/mcp/servers/{name}", s.patchMCPServer)
	mux.HandleFunc("DELETE /api/mcp/servers/{name}", s.removeMCPServer)
	mux.HandleFunc("POST /api/mcp/servers/{name}/sync", s.syncMCPServer)
	mux.HandleFunc("GET /api/mcp/servers/{name}/tools", s.listMCPTools)
	mux.HandleFunc("PATCH /api/mcp/servers/{name}/tools/{tool}", s.patchMCPTool)

	mux.HandleFunc("GET /api/local-models", s.listLocalModels)
	mux.HandleFunc("GET /api/local-models/search", s.searchLocalModels)
	mux.HandleFunc("POST /api/local-models", s.pullLocalModel)
	mux.HandleFunc("DELETE /api/local-models/{id}", s.removeLocalModel)

	mux.HandleFunc("PUT /internal/mcp/catalog", s.putCatalog)
	mux.HandleFunc("PUT /internal/mcp/servers/{name}/tools", s.putMCPTools)
	mux.HandleFunc("PATCH /internal/mcp/servers/{name}", s.patchMCPServerStatus)
	mux.HandleFunc("POST /internal/local-models/status", s.localModelStatus)
}

// integrations returns the client of the service; nil means it is not configured.
func (s *Server) integrations() (*integrations.Client, error) {
	if s.Integrations == nil {
		return nil, integrations.ErrUnavailable
	}
	return s.Integrations, nil
}

// integrationsFailed answers a failed call to the service.
func (s *Server) integrationsFailed(w http.ResponseWriter, op string, err error) {
	var apiErr *llm.APIError
	switch {
	case errors.Is(err, integrations.ErrUnavailable):
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusServiceUnavailable,
			Message:    "the integrations service is not running: set integrations.command and restart llmhub serve",
			Type:       "api_error",
			Code:       "integrations_unavailable",
		})
	case errors.Is(err, integrations.ErrTimeout):
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusGatewayTimeout,
			Message:    "the integrations service did not answer in time",
			Type:       "api_error",
			Code:       "integrations_timeout",
		})
	case errors.As(err, &apiErr):
		s.Logger.Warn(op, "status", apiErr.HTTPStatus, "code", apiErr.Code)
		writeError(w, apiErr)
	default:
		s.internalError(w, op, err)
	}
}

// background runs fn after the request has been answered: connecting an MCP server
// may install its package first. Close cancels ctx and waits for fn.
func (s *Server) background(fn func(ctx context.Context)) {
	s.bg.Go(func() { fn(s.stopCtx) })
}

func notFoundError(code, format string, args ...any) *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusNotFound,
		Message:    fmt.Sprintf(format, args...),
		Type:       "invalid_request_error",
		Code:       code,
	}
}

func invalidParam(param, format string, args ...any) *llm.APIError {
	e := badRequest("invalid_parameter", fmt.Sprintf(format, args...))
	e.Param = param
	return e
}
