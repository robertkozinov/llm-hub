package integrations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/robertkozinov/llm-hub/core/internal/agent"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

// ErrServerDisabled: the user switched the MCP server off; its tools are not called.
var ErrServerDisabled = errors.New("MCP server is disabled")

// EnvSecret is the keychain entry with the env of an MCP server (decision 5): a JSON
// object, e.g. {"GITHUB_TOKEN": "..."}. Env never goes to the database.
func EnvSecret(server string) string { return "mcp:" + server }

// LoadEnv reads the env of a server; a server without one has an empty env.
func LoadEnv(s secrets.Store, server string) (map[string]string, error) {
	raw, err := s.Get(EnvSecret(server))
	if errors.Is(err, secrets.ErrNotFound) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	if err := json.Unmarshal([]byte(raw), &env); err != nil {
		return nil, fmt.Errorf("env of MCP server %s in the keychain is not a JSON object", server)
	}
	return env, nil
}

// SaveEnv replaces the env of a server; an empty env deletes the entry.
func SaveEnv(s secrets.Store, server string, env map[string]string) error {
	if len(env) == 0 {
		err := s.Delete(EnvSecret(server))
		if errors.Is(err, secrets.ErrNotFound) {
			return nil
		}
		return err
	}
	b, err := json.Marshal(env)
	if err != nil {
		return err
	}
	return s.Set(EnvSecret(server), string(b))
}

// ServerConfigOf reads what the service needs to run a server: its row and its env.
func ServerConfigOf(ctx context.Context, db *store.DB, s secrets.Store, server string) (store.MCPServer, ServerConfig, error) {
	srv, err := db.MCPServer(ctx, server)
	if err != nil {
		return srv, ServerConfig{}, err
	}
	env, err := LoadEnv(s, server)
	if err != nil {
		return srv, ServerConfig{}, err
	}
	return srv, ServerConfig{Transport: srv.Transport, CommandOrURL: srv.CommandOrURL, Env: env}, nil
}

var _ agent.ToolCaller = (*Tools)(nil)

// Tools calls MCP tools for the agent loop: it fills in the server's command and env.
// Permissions are the loop's business, not checked here.
type Tools struct {
	DB      *store.DB
	Secrets secrets.Store
	Client  *Client
}

// CallTool fails with store.ErrNotFound for an unknown or removed server,
// ErrServerDisabled for a switched-off one, ErrUnavailable and ErrTimeout from the service.
func (t *Tools) CallTool(ctx context.Context, server, tool string, args json.RawMessage) (json.RawMessage, bool, error) {
	srv, cfg, err := ServerConfigOf(ctx, t.DB, t.Secrets, server)
	if err != nil {
		return nil, false, err
	}
	if !srv.Enabled {
		return nil, false, fmt.Errorf("%s: %w", server, ErrServerDisabled)
	}
	return t.Client.CallTool(ctx, server, tool, args, cfg)
}
