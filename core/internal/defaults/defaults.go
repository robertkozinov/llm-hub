// Package defaults holds every default value of the gateway in one place.
// The database keeps only what the user has set; anything unset falls back to these,
// so a new release can change a default without touching user settings (ADR 11).
package defaults

import "time"

// Provider timeouts depend on the kind of provider, not on the provider itself:
// a local model is loaded into memory on the first request and computes slowly on a
// weak machine, whatever runs it (Ollama, LM Studio, ...).
const (
	// How long a provider may take to send the response headers: models think before the first byte.
	CloudFirstByteTimeout = 5 * time.Minute
	// How long a response body may stay silent.
	CloudIdleTimeout = 2 * time.Minute

	LocalFirstByteTimeout = 10 * time.Minute
	LocalIdleTimeout      = 5 * time.Minute
)

const (
	// How long unfinished requests may run after Ctrl+C.
	ShutdownTimeout = 5 * time.Second
	// After the shutdown timeout: how long stopped requests get to send their last error event.
	StopRequestsWait = time.Second

	// GET /models of a provider: for /v1/models and for the key check in keys add.
	ListModelsTimeout = 10 * time.Second

	// Images arrive as base64 inside the JSON request.
	MaxBodyBytes = 32 << 20
	// A broken or hostile provider must not exhaust gateway memory.
	MaxResponseBytes = 64 << 20
	// One SSE event; a tool call with large arguments or an image comes as one event.
	MaxEventBytes = 32 << 20
	// Silence longer than this makes the gateway send ": keep-alive" to a streaming client.
	KeepAliveInterval = 15 * time.Second

	// Request log entries waiting for the database; when full, new entries are dropped and counted.
	RequestLogQueue = 4096

	// max_tokens for Anthropic when neither the client nor the catalog gives one: the API requires it.
	AnthropicMaxTokens = 4096

	// Tool calls the agent loop makes for one user message (decision 8).
	AgentToolCallLimit = 20
	// How long a tool call with the ask permission waits for the user (decision 7).
	AgentApprovalTimeout = 5 * time.Minute

	CatalogDownloadTimeout = 30 * time.Second
	CatalogMaxBytes        = 32 << 20

	// The integrations service (plan of block 2). Its address is fixed, as the gateway's is.
	IntegrationsURL = "http://127.0.0.1:4100"
	// A tool call: MCP tools may run for a while (a search, a build).
	ToolCallTimeout = 2 * time.Minute
	// Connecting an MCP server may first install its package (npx, uvx).
	MCPConnectTimeout = 2 * time.Minute
	// Any other call to the integrations service.
	IntegrationsTimeout = 30 * time.Second
	// The pause before the integrations service is started again after it exits.
	IntegrationsRestartDelay = 2 * time.Second
	// How long the integrations service gets to exit after SIGTERM.
	IntegrationsStopWait = 5 * time.Second
	// Answers of the integrations service, a tool result included.
	IntegrationsMaxResponseBytes = 32 << 20
)
