// Package integrations connects the core to the integrations service on 127.0.0.1:4100
// (plan of block 2): the HTTP client of its API, MCP tool calls for the agent loop and
// the supervisor that runs the service as a child of serve.
package integrations

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

// ErrUnavailable means the service did not answer at all: it is not running or not
// started yet. Routes that need it answer 503 integrations_unavailable.
var ErrUnavailable = errors.New("the integrations service is not running")

// ErrTimeout means the service took longer than the call may take.
var ErrTimeout = errors.New("the integrations service did not answer in time")

// Client speaks the API of the integrations service. It sends the service password of
// serve: the service checks it, as the core checks it on /internal.
type Client struct {
	BaseURL string // zero: defaults.IntegrationsURL
	Token   string
	HTTP    *http.Client // nil: a client without its own timeout, calls set theirs

	// Zero means the value from package defaults.
	Timeout         time.Duration
	ToolCallTimeout time.Duration
	ConnectTimeout  time.Duration
}

// ServerConfig is what the service needs to run an MCP server: the core is the
// source of truth for it and sends it with every call (decision 4).
type ServerConfig struct {
	Transport    string            `json:"transport"`
	CommandOrURL string            `json:"command_or_url"`
	Env          map[string]string `json:"env"`
}

type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"input_schema"`
}

type SearchResult struct {
	HFRepo        string   `json:"hf_repo"`
	Quantizations []string `json:"quantizations"`
	SizeBytes     *int64   `json:"size_bytes"`
	Downloads     *int64   `json:"downloads"`
}

func (c *Client) Health(ctx context.Context) error {
	return c.do(ctx, c.timeout(), http.MethodGet, "/health", nil, nil)
}

// RefreshCatalog asks the service to fetch the MCP registry; it sends the catalog
// back with PUT /internal/mcp/catalog.
func (c *Client) RefreshCatalog(ctx context.Context) error {
	return c.do(ctx, c.timeout(), http.MethodPost, "/mcp/catalog/refresh", nil, nil)
}

// Connect starts the server on the service and returns its tools.
func (c *Client) Connect(ctx context.Context, name string, cfg ServerConfig) ([]Tool, error) {
	var resp struct {
		Tools []Tool `json:"tools"`
	}
	d := cmp.Or(c.ConnectTimeout, defaults.MCPConnectTimeout)
	err := c.do(ctx, d, http.MethodPost, "/mcp/servers/"+url.PathEscape(name)+"/connect", withEnv(cfg), &resp)
	return resp.Tools, err
}

func (c *Client) Stop(ctx context.Context, name string) error {
	return c.do(ctx, c.timeout(), http.MethodPost, "/mcp/servers/"+url.PathEscape(name)+"/stop", nil, nil)
}

// CallTool runs a tool; content is the MCP content array as the service gives it.
func (c *Client) CallTool(ctx context.Context, server, tool string, args json.RawMessage, cfg ServerConfig) (json.RawMessage, bool, error) {
	if len(args) == 0 {
		args = json.RawMessage(`{}`)
	}
	cfg = withEnv(cfg)
	req := struct {
		Server    string          `json:"server"`
		Tool      string          `json:"tool"`
		Arguments json.RawMessage `json:"arguments"`
		ServerConfig
	}{server, tool, args, cfg}
	var resp struct {
		Content json.RawMessage `json:"content"`
		IsError bool            `json:"is_error"`
	}
	d := cmp.Or(c.ToolCallTimeout, defaults.ToolCallTimeout)
	if err := c.do(ctx, d, http.MethodPost, "/mcp/tools/call", req, &resp); err != nil {
		return nil, false, err
	}
	if len(resp.Content) == 0 || string(resp.Content) == "null" {
		resp.Content = json.RawMessage(`[]`)
	}
	return resp.Content, resp.IsError, nil
}

func (c *Client) SearchModels(ctx context.Context, query string) ([]SearchResult, error) {
	var resp struct {
		Data []SearchResult `json:"data"`
	}
	err := c.do(ctx, c.timeout(), http.MethodGet, "/local/search?"+url.Values{"query": {query}}.Encode(), nil, &resp)
	if resp.Data == nil {
		resp.Data = []SearchResult{}
	}
	return resp.Data, err
}

// PullModel starts a download under the Ollama name the core has chosen; progress
// comes with POST /internal/local-models/status.
func (c *Client) PullModel(ctx context.Context, hfRepo, quantization, ollamaName string) error {
	body := map[string]string{"hf_repo": hfRepo, "quantization": quantization, "ollama_name": ollamaName}
	return c.do(ctx, c.timeout(), http.MethodPost, "/local/models/pull", body, nil)
}

// DeleteModel removes the model from Ollama. Its name has slashes ("hf.co/org/repo:Q4"),
// so it goes escaped as one path segment.
func (c *Client) DeleteModel(ctx context.Context, ollamaName string) error {
	return c.do(ctx, c.timeout(), http.MethodDelete, "/local/models/"+url.PathEscape(ollamaName), nil, nil)
}

func (c *Client) timeout() time.Duration {
	return cmp.Or(c.Timeout, defaults.IntegrationsTimeout)
}

func withEnv(cfg ServerConfig) ServerConfig {
	if cfg.Env == nil {
		cfg.Env = map[string]string{}
	}
	return cfg
}

// do sends in as JSON and decodes a 2xx answer into out. A non-2xx answer in the
// OpenAI error format comes back as *llm.APIError with the service's status.
func (c *Client) do(ctx context.Context, timeout time.Duration, method, path string, in, out any) error {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var body io.Reader
	if in != nil {
		b, err := json.Marshal(in)
		if err != nil {
			return err
		}
		body = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimSuffix(cmp.Or(c.BaseURL, defaults.IntegrationsURL), "/")+path, body)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.Token)
	if in != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	hc := c.HTTP
	if hc == nil {
		hc = http.DefaultClient
	}
	resp, err := hc.Do(req)
	if err != nil {
		switch {
		case errors.Is(ctx.Err(), context.DeadlineExceeded):
			return fmt.Errorf("%s %s: %w", method, routeOf(path), ErrTimeout)
		case ctx.Err() != nil: // the caller gave up
			return ctx.Err()
		}
		return fmt.Errorf("%w: %v", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	r := io.LimitReader(resp.Body, defaults.IntegrationsMaxResponseBytes)
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return serviceError(resp.StatusCode, r)
	}
	if out == nil || resp.StatusCode == http.StatusNoContent {
		io.Copy(io.Discard, r)
		return nil
	}
	if err := json.NewDecoder(r).Decode(out); err != nil {
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return fmt.Errorf("%s %s: %w", method, routeOf(path), ErrTimeout)
		}
		return &llm.APIError{
			HTTPStatus: http.StatusBadGateway,
			Message:    fmt.Sprintf("the integrations service sent a broken answer to %s %s: %v", method, routeOf(path), err),
			Type:       "api_error",
			Code:       "integrations_error",
		}
	}
	return nil
}

// serviceError keeps the service's own error when it is in the OpenAI format: its
// code is for the GUI (ADR 10). Anything else is 502 integrations_error.
func serviceError(status int, r io.Reader) error {
	b, _ := io.ReadAll(io.LimitReader(r, 64<<10))
	var body llm.ErrorBody
	if json.Unmarshal(b, &body) == nil && body.Error != nil && body.Error.Message != "" {
		body.Error.HTTPStatus = status
		body.Error.Type = cmp.Or(body.Error.Type, "api_error")
		return body.Error
	}
	text := strings.TrimSpace(string(b))
	if len(text) > 300 {
		text = text[:300]
	}
	return &llm.APIError{
		HTTPStatus: http.StatusBadGateway,
		Message:    fmt.Sprintf("the integrations service answered %d: %s", status, cmp.Or(text, http.StatusText(status))),
		Type:       "api_error",
		Code:       "integrations_error",
	}
}

// routeOf drops the query: a search query is the user's text.
func routeOf(path string) string {
	p, _, _ := strings.Cut(path, "?")
	return p
}
