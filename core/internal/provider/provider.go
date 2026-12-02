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

	// Resolved for the provider's kind by whoever builds the Conn; zero means the cloud default.
	FirstByteTimeout time.Duration // wait for the response headers
	IdleTimeout      time.Duration // silence inside the response body
}

type Stream interface {
	Recv() (*llm.ChatResponse, error) // io.EOF is the normal end of the stream
	Close() error
}

type Adapter interface {
	Chat(ctx context.Context, c Conn, req *llm.ChatRequest) (*llm.ChatResponse, error)
	ChatStream(ctx context.Context, c Conn, req *llm.ChatRequest) (Stream, error)
	ListModels(ctx context.Context, c Conn) ([]llm.Model, error)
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
