package server

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// The MCP registry has thousands of servers; a tool list carries JSON schemas.
const maxInternalBodyBytes = 32 << 20

// putCatalog is PUT /internal/mcp/catalog: the whole catalog from the registry.
func (s *Server) putCatalog(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Entries []struct {
			RegistryName  string          `json:"registry_name"`
			Version       string          `json:"version"`
			Description   string          `json:"description"`
			PackageType   string          `json:"package_type"`
			RunConfig     json.RawMessage `json:"run_config"`
			IsRecommended bool            `json:"is_recommended"`
		} `json:"entries"`
	}
	if apiErr := readJSONLimit(w, r, &req, maxInternalBodyBytes); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	entries := make([]store.CatalogEntry, 0, len(req.Entries))
	for _, e := range req.Entries {
		if e.RegistryName == "" {
			writeError(w, invalidParam("registry_name", "an entry has an empty registry_name"))
			return
		}
		switch e.PackageType {
		case "", "npm", "pypi", "remote":
		default:
			writeError(w, invalidParam("package_type", "entry %s: package_type must be npm, pypi or remote", e.RegistryName))
			return
		}
		if string(e.RunConfig) == "null" {
			e.RunConfig = nil
		}
		entries = append(entries, store.CatalogEntry{
			RegistryName: e.RegistryName,
			Version:      e.Version,
			Description:  e.Description,
			PackageType:  e.PackageType,
			RunConfig:    e.RunConfig,
			Recommended:  e.IsRecommended,
		})
	}
	if err := s.DB.ReplaceCatalog(r.Context(), entries); err != nil {
		s.internalError(w, "save MCP catalog", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// putMCPTools is PUT /internal/mcp/servers/{name}/tools; permissions follow rule 6.
func (s *Server) putMCPTools(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Tools []struct {
			Name        string          `json:"name"`
			Description string          `json:"description"`
			InputSchema json.RawMessage `json:"input_schema"`
		} `json:"tools"`
	}
	if apiErr := readJSONLimit(w, r, &req, maxInternalBodyBytes); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	tools := make([]store.MCPTool, 0, len(req.Tools))
	for _, t := range req.Tools {
		if t.Name == "" {
			writeError(w, invalidParam("name", "a tool has an empty name"))
			return
		}
		tools = append(tools, store.MCPTool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
	}
	err := s.DB.SyncMCPTools(r.Context(), name, tools)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, mcpServerNotFound(name))
		return
	}
	if err != nil {
		s.internalError(w, "save MCP tools", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// patchMCPServerStatus is PATCH /internal/mcp/servers/{name}: the service's view of the server.
func (s *Server) patchMCPServerStatus(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req struct {
		Status    string `json:"status"`
		LastError string `json:"last_error"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	switch req.Status {
	case store.MCPRunning, store.MCPStopped, store.MCPError:
	default:
		writeError(w, invalidParam("status", "status must be running, stopped or error"))
		return
	}
	err := s.DB.SetMCPServerStatus(r.Context(), name, req.Status, req.LastError)
	if errors.Is(err, store.ErrNotFound) {
		writeError(w, mcpServerNotFound(name))
		return
	}
	if err != nil {
		s.internalError(w, "save MCP server status", err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
