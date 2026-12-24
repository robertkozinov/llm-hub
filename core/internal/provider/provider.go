// Package provider defines what the gateway needs from a provider adapter
// and how provider failures become gateway errors (ADR 3).
package provider

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/llm"
)

type Conn struct {
	Code    string
	BaseURL string
	APIKey  string // empty for providers without keys (Ollama)
	API     string // which adapter speaks to the provider: APIOpenAI, APIAnthropic or APIGemini

	// ModelMaxOutput is limit.output of the requested model in the catalog, 0 if unknown.
	// Set per request: Anthropic needs max_tokens even when the client did not send it.
	ModelMaxOutput int

	// Resolved for the provider's kind by whoever builds the Conn; zero means the cloud default.
	FirstByteTimeout time.Duration // wait for the response headers
	IdleTimeout      time.Duration // silence inside the response body
}

type Stream interface {
	Recv() (*llm.ChatResponse, error) // io.EOF is the normal end of the stream
	Close() error
}

// PartialUsager is a Stream whose provider reports usage before the end of the stream.
// It is asked only about an interrupted stream (ADR 18).
type PartialUsager interface {
	// PartialUsage returns what the provider has reported so far, or nil. A zero
	// CompletionTokens means the answer is not counted yet; final means that the counts
	// cover the whole answer.
	PartialUsage() (u *llm.Usage, final bool)
}

type Adapter interface {
	Chat(ctx context.Context, c Conn, req *llm.ChatRequest) (*llm.ChatResponse, error)
	ChatStream(ctx context.Context, c Conn, req *llm.ChatRequest) (Stream, error)
	ListModels(ctx context.Context, c Conn) ([]llm.Model, error)
}

// The APIs a provider may speak (ADR 3).
const (
	APIOpenAI    = "" // OpenAI-compatible: every custom provider
	APIAnthropic = "anthropic"
	APIGemini    = "gemini"
)

// Mux picks the adapter by Conn.API. It must have an adapter for APIOpenAI.
type Mux map[string]Adapter

var _ Adapter = Mux(nil)

func (m Mux) pick(c Conn) Adapter {
	if a, ok := m[c.API]; ok {
		return a
	}
	return m[APIOpenAI]
}

func (m Mux) Chat(ctx context.Context, c Conn, req *llm.ChatRequest) (*llm.ChatResponse, error) {
	return m.pick(c).Chat(ctx, c, req)
}

func (m Mux) ChatStream(ctx context.Context, c Conn, req *llm.ChatRequest) (Stream, error) {
	return m.pick(c).ChatStream(ctx, c, req)
}

func (m Mux) ListModels(ctx context.Context, c Conn) ([]llm.Model, error) {
	return m.pick(c).ListModels(ctx, c)
}

// OllamaShow is answered by the OpenAI-compatible adapter, which knows Ollama's own API.
func (m Mux) OllamaShow(ctx context.Context, c Conn, model string) (ModelDetails, error) {
	shower, ok := m[APIOpenAI].(interface {
		OllamaShow(context.Context, Conn, string) (ModelDetails, error)
	})
	if !ok {
		return ModelDetails{}, fmt.Errorf("%s: model details are not supported", c.Code)
	}
	return shower.OllamaShow(ctx, c, model)
}

// Unsupported is the answer to an OpenAI parameter the provider has no equivalent for
// (ADR 12). The request does not reach the provider.
func Unsupported(provider, param string) *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusBadRequest,
		Message:    fmt.Sprintf("%s does not support the parameter %s: remove it or use another model", provider, param),
		Type:       "invalid_request_error",
		Code:       "unsupported_parameter",
		Param:      param,
	}
}

// UpstreamError is a non-2xx response from a provider or an error event inside its stream.
type UpstreamError struct {
	Provider   string
	Status     int    // provider's HTTP status; 0 for an error inside a stream
	Message    string // error.message from the provider, or the start of a non-JSON body
	Type       string
	Code       string
	RetryAfter string
}

func (e *UpstreamError) Error() string {
	if e.Status == 0 {
		return fmt.Sprintf("%s: stream error: %s", e.Provider, e.Message)
	}
	return fmt.Sprintf("%s: HTTP %d: %s", e.Provider, e.Status, e.Message)
}

// NewHTTPClient returns a client for provider requests. It has no overall timeout:
// streams may run for minutes. Only connecting is limited here; the wait for headers
// is per provider (Conn.FirstByteTimeout), so it is not set on the shared transport.
func NewHTTPClient() *http.Client {
	t := http.DefaultTransport.(*http.Transport).Clone() // keeps proxy settings from the environment
	t.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	t.TLSHandshakeTimeout = 10 * time.Second
	t.MaxIdleConnsPerHost = 16 // default 2 would reconnect on every parallel request
	return &http.Client{Transport: t}
}

// ModelDetails is what a local runtime says about one of its models. Pointer fields
// are nil when it does not say.
type ModelDetails struct {
	Chat       bool
	Context    *int64
	ToolCall   *bool
	Reasoning  *bool
	Attachment *bool
}
