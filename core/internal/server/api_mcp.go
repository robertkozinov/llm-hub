package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"

	"github.com/robertkozinov/llm-hub/core/internal/integrations"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// The model sees a tool as "<server>__<tool>" (decision 9), so a server name has no
// underscores: the first "__" always ends it.
var mcpServerNameRe = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,31}$`)

type catalogEntryView struct {
	RegistryName  string `json:"registry_name"`
	Version       string `json:"version"`
	Description   string `json:"description"`
	PackageType   string `json:"package_type"`
	IsRecommended bool   `json:"is_recommended"`
}

func (s *Server) listCatalog(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	recommended := false
	if v := q.Get("recommended"); v != "" {
		b, err := strconv.ParseBool(v)
		if err != nil {
			writeError(w, invalidParam("recommended", "recommended must be true or false"))
			return
		}
		recommended = b
	}
	entries, err := s.DB.Catalog(r.Context(), q.Get("query"), recommended)
	if err != nil {
		s.internalError(w, "list MCP catalog", err)
		return
	}
	data := []catalogEntryView{}
	for _, e := range entries {
		data = append(data, catalogEntryView{
			RegistryName:  e.RegistryName,
			Version:       e.Version,
			Description:   e.Description,
			PackageType:   e.PackageType,
			IsRecommended: e.Recommended,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

// refreshCatalog only asks: the service fetches the registry and sends it back to
// PUT /internal/mcp/catalog.
func (s *Server) refreshCatalog(w http.ResponseWriter, r *http.Request) {
	c, err := s.integrations()
	if err == nil {
		err = c.RefreshCatalog(r.Context())
	}
	if err != nil {
		s.integrationsFailed(w, "refresh MCP catalog", err)
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

type mcpServerView struct {
	Name         string  `json:"name"`
	CatalogEntry *string `json:"catalog_entry"` // registry name; null: added by hand
	Transport    string  `json:"transport"`
	CommandOrURL string  `json:"command_or_url"`
	Enabled      bool    `json:"enabled"`
	Status       string  `json:"status"`
	LastError    *string `json:"last_error"`
	Tools        int     `json:"tools"` // number of available tools
}

func serverView(m store.MCPServer) mcpServerView {
	return mcpServerView{
		Name:         m.Name,
		CatalogEntry: nullable(m.CatalogEntry),
		Transport:    m.Transport,
		CommandOrURL: m.CommandOrURL,
		Enabled:      m.Enabled,
		Status:       m.Status,
		LastError:    nullable(m.LastError),
		Tools:        m.Tools,
	}
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (s *Server) listMCPServers(w http.ResponseWriter, r *http.Request) {
	servers, err := s.DB.MCPServers(r.Context())
	if err != nil {
		s.internalError(w, "list MCP servers", err)
		return
	}
	data := []mcpServerView{}
	for _, m := range servers {
		data = append(data, serverView(m))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

type addMCPServerRequest struct {
	Name         string            `json:"name"`
	CatalogEntry string            `json:"catalog_entry"`
	Transport    string            `json:"transport"`
	CommandOrURL string            `json:"command_or_url"`
	Env          map[string]string `json:"env"`
}

// addMCPServer saves the server, its env to the keychain, then asks the service to
// connect it in the background: installing a package may take a minute. The GUI sees
// the result in status and tools.
func (s *Server) addMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	var req addMCPServerRequest
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	m, apiErr := s.planMCPServer(ctx, req)
	if apiErr != nil {
		writeError(w, apiErr)
		return
	}

	s.mcpMu.Lock()
	err := s.saveMCPServer(ctx, m, req.Env)
	s.mcpMu.Unlock()
	switch {
	case errors.Is(err, store.ErrMCPServerNameTaken):
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusConflict,
			Message:    fmt.Sprintf("an MCP server named %q already exists: pick another name or remove it first", req.Name),
			Type:       "invalid_request_error",
			Code:       "mcp_server_name_taken",
		})
		return
	case err != nil:
		s.changeFailed(w, "add MCP server", req.Name, err)
		return
	}
	s.background(func(ctx context.Context) { s.connectMCPServer(ctx, req.Name) })

	saved, err := s.DB.MCPServer(ctx, req.Name)
	if err != nil {
		s.internalError(w, "add MCP server", err)
		return
	}
	writeJSON(w, http.StatusCreated, serverView(saved))
}

// saveMCPServer runs under mcpMu, so the name check and the keychain write are not
// raced by another add of the same name, whose env this one would overwrite.
func (s *Server) saveMCPServer(ctx context.Context, m store.MCPServer, env map[string]string) error {
	if _, err := s.DB.MCPServer(ctx, m.Name); err == nil {
		return store.ErrMCPServerNameTaken
	} else if !errors.Is(err, store.ErrNotFound) {
		return err
	}
	if err := integrations.SaveEnv(s.Secrets, m.Name, env); err != nil {
		return &keychainError{err}
	}
	if err := s.DB.AddMCPServer(ctx, m); err != nil {
		if derr := integrations.SaveEnv(s.Secrets, m.Name, nil); derr != nil {
			s.Logger.Warn("take back MCP server env", "server", m.Name, "error", derr)
		}
		return err
	}
	return nil
}

func (s *Server) planMCPServer(ctx context.Context, req addMCPServerRequest) (store.MCPServer, *llm.APIError) {
	if !mcpServerNameRe.MatchString(req.Name) {
		return store.MCPServer{}, invalidParam("name",
			"MCP server name %q: use up to 32 latin letters, digits and hyphens", req.Name)
	}
	m := store.MCPServer{Name: req.Name, Transport: req.Transport, CommandOrURL: req.CommandOrURL}
	if req.CatalogEntry != "" {
		if req.Transport != "" || req.CommandOrURL != "" {
			return m, invalidParam("catalog_entry", "pass either catalog_entry or transport and command_or_url, not both")
		}
		e, err := s.DB.CatalogEntry(ctx, req.CatalogEntry)
		if errors.Is(err, store.ErrNotFound) {
			return m, invalidParam("catalog_entry", "no MCP catalog entry %q: refresh the catalog and try again", req.CatalogEntry)
		}
		if err != nil {
			s.Logger.Error("add MCP server", "error", err)
			return m, internalError()
		}
		var rc store.RunConfig
		if len(e.RunConfig) > 0 {
			json.Unmarshal(e.RunConfig, &rc) // a broken run_config is reported below as missing
		}
		if rc.Transport == "" || rc.CommandOrURL == "" {
			return m, invalidParam("catalog_entry",
				"MCP catalog entry %q does not say how to run it: add the server with transport and command_or_url", req.CatalogEntry)
		}
		m.CatalogEntry, m.Transport, m.CommandOrURL = req.CatalogEntry, rc.Transport, rc.CommandOrURL
	}
	switch m.Transport {
	case "stdio":
		if m.CommandOrURL == "" {
			return m, invalidParam("command_or_url", "command_or_url is empty: give the command that starts the server")
		}
	case "http":
		u, err := url.Parse(m.CommandOrURL)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
			return m, invalidParam("command_or_url", "command_or_url %q is not an http(s) URL", m.CommandOrURL)
		}
	default:
		return m, invalidParam("transport", "transport must be stdio or http")
	}
	for k := range req.Env {
		if k == "" {
			return m, invalidParam("env", "env has an empty variable name")
		}
	}
	return m, nil
}

// connectMCPServer asks the service to start the server and records its tools.
// A failure lands in status and last_error for the GUI.
func (s *Server) connectMCPServer(ctx context.Context, name string) error {
	err := s.connect(ctx, name)
	if err != nil && ctx.Err() == nil {
		msg := err.Error()
		var apiErr *llm.APIError
		switch {
		case errors.Is(err, integrations.ErrUnavailable):
			msg = "the integrations service is not running"
		case errors.As(err, &apiErr):
			msg = apiErr.Message
		}
		if serr := s.DB.SetMCPServerStatus(context.WithoutCancel(ctx), name, store.MCPError, msg); serr != nil &&
			!errors.Is(serr, store.ErrNotFound) {
			s.Logger.Warn("save MCP server status", "server", name, "error", serr)
		}
		s.Logger.Warn("connect MCP server", "server", name, "error", msg)
	}
	return err
}

func (s *Server) connect(ctx context.Context, name string) error {
	c, err := s.integrations()
	if err != nil {
		return err
	}
	_, cfg, err := integrations.ServerConfigOf(ctx, s.DB, s.Secrets, name)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return err
		}
		return &keychainError{err}
	}
	tools, err := c.Connect(ctx, name, cfg)
	if err != nil {
		return err
	}
	if err := s.DB.SyncMCPTools(ctx, name, storeTools(tools)); err != nil {
		return err
	}
	return s.DB.SetMCPServerStatus(ctx, name, store.MCPRunning, "")
}

func (s *Server) stopMCPServer(ctx context.Context, name string) {
	c, err := s.integrations()
	if err == nil {
		err = c.Stop(ctx, name)
	}
	if err != nil && !errors.Is(err, integrations.ErrUnavailable) {
		s.Logger.Warn("stop MCP server", "server", name, "error", err)
	}
}

func storeTools(tools []integrations.Tool) []store.MCPTool {
	out := make([]store.MCPTool, 0, len(tools))
	for _, t := range tools {
		out = append(out, store.MCPTool{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema})
	}
	return out
}

func mcpServerNotFound(name string) *llm.APIError {
	return notFoundError("mcp_server_not_found", "no MCP server named %q", name)
}

// mcpServerFailed answers an error of a route about one server.
func (s *Server) mcpServerFailed(w http.ResponseWriter, op, name string, err error) {
	switch {
	case errors.Is(err, store.ErrNotFound):
		writeError(w, mcpServerNotFound(name))
	case errors.As(err, new(*keychainError)):
		s.changeFailed(w, op, name, err)
	default:
		s.integrationsFailed(w, op, err)
	}
}

// patchMCPServer switches a server on or off and replaces its env. A change that
// matters to a running server reconnects it in the background.
func (s *Server) patchMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	var req struct {
		Enabled *bool              `json:"enabled"`
		Env     *map[string]string `json:"env"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	s.mcpMu.Lock()
	m, err := s.DB.MCPServer(ctx, name)
	if err == nil && req.Env != nil {
		if serr := integrations.SaveEnv(s.Secrets, name, *req.Env); serr != nil {
			err = &keychainError{serr}
		}
	}
	if err == nil && req.Enabled != nil {
		err = s.DB.SetMCPServerEnabled(ctx, name, *req.Enabled)
	}
	s.mcpMu.Unlock()
	if err != nil {
		s.mcpServerFailed(w, "change MCP server", name, err)
		return
	}

	enabled := m.Enabled
	if req.Enabled != nil {
		enabled = *req.Enabled
	}
	switch {
	case !enabled && m.Enabled:
		s.background(func(ctx context.Context) {
			s.stopMCPServer(ctx, name)
			if err := s.DB.SetMCPServerStatus(ctx, name, store.MCPStopped, ""); err != nil && !errors.Is(err, store.ErrNotFound) {
				s.Logger.Warn("save MCP server status", "server", name, "error", err)
			}
		})
	case enabled && (!m.Enabled || req.Env != nil):
		s.background(func(ctx context.Context) { s.connectMCPServer(ctx, name) })
	}

	saved, err := s.DB.MCPServer(ctx, name)
	if err != nil {
		s.mcpServerFailed(w, "change MCP server", name, err)
		return
	}
	writeJSON(w, http.StatusOK, serverView(saved))
}

// removeMCPServer deletes the server, or hides it when chats have calls of its tools.
// The env goes first: if the database then fails, a second remove finishes the job.
func (s *Server) removeMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	s.mcpMu.Lock()
	_, err := s.DB.MCPServer(ctx, name)
	if err == nil {
		if serr := integrations.SaveEnv(s.Secrets, name, nil); serr != nil {
			err = &keychainError{serr}
		}
	}
	if err == nil {
		_, err = s.DB.RemoveMCPServer(ctx, name)
	}
	s.mcpMu.Unlock()
	if err != nil {
		s.mcpServerFailed(w, "remove MCP server", name, err)
		return
	}
	s.background(func(ctx context.Context) { s.stopMCPServer(ctx, name) })
	w.WriteHeader(http.StatusNoContent)
}

// syncMCPServer reconnects the server now and answers with what came of it.
func (s *Server) syncMCPServer(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	name := r.PathValue("name")
	m, err := s.DB.MCPServer(ctx, name)
	if err == nil && !m.Enabled {
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusConflict,
			Message:    fmt.Sprintf("MCP server %q is disabled: enable it first", name),
			Type:       "invalid_request_error",
			Code:       "mcp_server_disabled",
		})
		return
	}
	if err == nil {
		err = s.connectMCPServer(ctx, name)
	}
	if err != nil {
		s.mcpServerFailed(w, "sync MCP server", name, err)
		return
	}
	saved, err := s.DB.MCPServer(ctx, name)
	if err != nil {
		s.mcpServerFailed(w, "sync MCP server", name, err)
		return
	}
	writeJSON(w, http.StatusOK, serverView(saved))
}

type mcpToolView struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
	Permission  string          `json:"permission"`
}

func toolView(t store.MCPTool) mcpToolView {
	v := mcpToolView{Name: t.Name, Description: t.Description, InputSchema: t.InputSchema, Permission: t.Permission}
	if len(v.InputSchema) == 0 {
		v.InputSchema = json.RawMessage(`null`)
	}
	return v
}

func (s *Server) listMCPTools(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	tools, err := s.DB.MCPTools(r.Context(), name)
	if err != nil {
		s.mcpServerFailed(w, "list MCP tools", name, err)
		return
	}
	data := []mcpToolView{}
	for _, t := range tools {
		data = append(data, toolView(t))
	}
	writeJSON(w, http.StatusOK, map[string]any{"data": data})
}

func (s *Server) patchMCPTool(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	server, tool := r.PathValue("name"), r.PathValue("tool")
	var req struct {
		Permission string `json:"permission"`
	}
	if apiErr := readJSON(w, r, &req); apiErr != nil {
		writeError(w, apiErr)
		return
	}
	switch req.Permission {
	case store.PermissionAsk, store.PermissionAllow, store.PermissionDeny:
	default:
		e := badRequest("invalid_permission", "permission must be ask, allow or deny")
		e.Param = "permission"
		writeError(w, e)
		return
	}
	tools, err := s.DB.MCPTools(ctx, server)
	if err != nil {
		s.mcpServerFailed(w, "change MCP tool", server, err)
		return
	}
	for _, t := range tools {
		if t.Name != tool {
			continue
		}
		if err := s.DB.SetToolPermission(ctx, server, tool, req.Permission); err != nil {
			s.internalError(w, "change MCP tool", err)
			return
		}
		t.Permission = req.Permission
		writeJSON(w, http.StatusOK, toolView(t))
		return
	}
	writeError(w, notFoundError("mcp_tool_not_found", "MCP server %q has no tool %q", server, tool))
}
