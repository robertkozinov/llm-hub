// Package server is the gateway's HTTP API: /v1 in the OpenAI format (ADR 2) and
// /api for our CLI and GUI (ADR 11).
package server

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/agent"
	"github.com/robertkozinov/llm-hub/core/internal/catalog"
	"github.com/robertkozinov/llm-hub/core/internal/defaults"
	"github.com/robertkozinov/llm-hub/core/internal/integrations"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/reqlog"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
	"github.com/robertkozinov/llm-hub/core/internal/store"
)

type Deps struct {
	DB           *store.DB
	Secrets      secrets.Store // provider keys by keychain_ref
	Adapter      provider.Adapter
	ServiceToken string // opens /api and /v1; new on every start, never stored
	DataDir      string
	Logger       *slog.Logger

	// Catalog marks models with prices and limits (ADR 5); nil: loaded from DataDir.
	Catalog *catalog.Catalog
	// UpdateCatalog fetches a fresh catalog for models sync; nil: no update.
	UpdateCatalog func(context.Context) (*catalog.Catalog, error)
	// Integrations is the client of the integrations service; nil: routes that need
	// it answer 503 integrations_unavailable.
	Integrations *integrations.Client

	// Tools runs MCP tools for the agent loop; nil: tool calls fail, the chat still works.
	Tools agent.ToolCaller

	// Zero means the value from package defaults.
	MaxBodyBytes      int64
	KeepAliveInterval time.Duration
	LogQueue          int // entries of the request log waiting for the database
	ToolCallLimit     int
	ApprovalTimeout   time.Duration
}

// Server is the only writer of the keychain and the database (ADR 11). Requests read
// an immutable snapshot of providers and passwords; a change builds a new snapshot
// and swaps it in whole, so the hot path takes no locks.
type Server struct {
	Deps
	handler http.Handler
	state   atomic.Pointer[state]
	writeMu sync.Mutex // one change of the store and its snapshot at a time
	catalog atomic.Pointer[catalog.Catalog]

	log       *reqlog.Writer
	agent     *agent.Runner
	approvals *agent.Approvals
	// stopCtx is cancelled by StopRequests: requests still running end with
	// gateway_shutting_down instead of being cut without a word.
	stopCtx context.Context
	stop    context.CancelFunc
	active  sync.WaitGroup // running /v1/chat/completions requests and agent turns
	running atomic.Int64   // how many of them, for the stopping message

	mcpMu sync.Mutex     // one change of MCP servers and their env at a time
	bg    sync.WaitGroup // work started by a request that outlives it, see background
}

// New builds the first snapshot: it reads every provider key from the keychain.
func New(ctx context.Context, d Deps) (*Server, error) {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	d.MaxBodyBytes = cmp.Or(d.MaxBodyBytes, defaults.MaxBodyBytes)
	d.KeepAliveInterval = cmp.Or(d.KeepAliveInterval, defaults.KeepAliveInterval)
	s := &Server{Deps: d}
	cat := d.Catalog
	if cat == nil {
		var err error
		if cat, err = catalog.Load(d.DataDir); err != nil {
			return nil, err
		}
	}
	s.catalog.Store(cat)
	if err := s.rebuild(ctx); err != nil {
		return nil, err
	}
	s.stopCtx, s.stop = context.WithCancel(context.Background())
	s.log = reqlog.Start(d.DB.AddLog, d.LogQueue, d.Logger)
	s.approvals = agent.NewApprovals()
	s.agent = &agent.Runner{DB: d.DB, Model: agentModel{s}, Tools: d.Tools, Approvals: s.approvals, Logger: d.Logger,
		ToolCallLimit: d.ToolCallLimit, ApprovalTimeout: d.ApprovalTimeout, CanCallTools: s.canCallTools}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("/v1/chat/completions", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("/v1/models", methodNotAllowed(http.MethodGet))
	s.routeAPI(mux)
	s.routeIntegrations(mux)
	mux.HandleFunc("/", notFound)

	s.handler = s.logRequests(s.auth(mux))
	return s, nil
}

// canCallTools withholds tools only from a model the gateway knows cannot call them:
// the model list first (it has Ollama's /api/show), then the catalog for a model no
// list has described yet. Unknown: the provider decides (ADR 17).
func (s *Server) canCallTools(conv store.Conversation) bool {
	if conv.ToolCall != nil {
		return *conv.ToolCall
	}
	code, name, _ := strings.Cut(conv.Model, "/")
	if info, ok := s.catalog.Load().Lookup(code, name); ok && info.ToolCall != nil {
		return *info.ToolCall
	}
	return true
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// begin tracks a chat request or an agent turn until the returned func is called.
func (s *Server) begin() (end func()) {
	s.active.Add(1)
	s.running.Add(1)
	return func() {
		s.running.Add(-1)
		s.active.Done()
	}
}

// Running is the number of unfinished chat requests and agent turns.
func (s *Server) Running() int64 { return s.running.Load() }

// StopRequests ends the chat requests that are still running: a stream gets an error
// event, a plain request a 503, and both get their log entries. Then it waits up to
// wait for them to return. Call it when the graceful shutdown of http.Server is out of time.
func (s *Server) StopRequests(wait time.Duration) {
	s.stop()
	done := make(chan struct{})
	go func() {
		s.active.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(wait):
	}
}

// Close stops background work and writes the rest of the request log. Call it after
// the HTTP server has stopped: entries of requests that end later are dropped and counted.
func (s *Server) Close() {
	s.stop()
	s.bg.Wait()
	s.log.Close()
}

// logProviderError leaves out the provider's own message: it may quote the API key
// ("Incorrect API key provided: sk-...") or the user's text. The client still gets it.
func (s *Server) logProviderError(msg, code string, err error) {
	attrs := []any{"provider", code}
	var up *provider.UpstreamError
	var ue *url.Error
	switch {
	case errors.As(err, &up):
		attrs = append(attrs, "status", up.Status, "type", up.Type, "code", up.Code)
	case errors.As(err, &ue):
		attrs = append(attrs, "error", ue.Err) // without the URL: a base_url may carry a key in its query
	default:
		attrs = append(attrs, "error", err)
	}
	s.Logger.Warn(msg, attrs...)
}

func notFound(w http.ResponseWriter, r *http.Request) {
	writeError(w, &llm.APIError{
		HTTPStatus: http.StatusNotFound,
		Message:    fmt.Sprintf("Invalid URL (%s %s)", r.Method, r.URL.Path),
		Type:       "invalid_request_error",
		Code:       "unknown_url",
	})
}

func methodNotAllowed(allowed string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Allow", allowed)
		writeError(w, &llm.APIError{
			HTTPStatus: http.StatusMethodNotAllowed,
			Message:    fmt.Sprintf("method %s is not allowed for %s, use %s", r.Method, r.URL.Path, allowed),
			Type:       "invalid_request_error",
			Code:       "method_not_allowed",
		})
	}
}

func internalError() *llm.APIError {
	return &llm.APIError{
		HTTPStatus: http.StatusInternalServerError,
		Message:    "internal gateway error",
		Type:       "api_error",
		Code:       "internal_error",
	}
}

// requestInfo is filled by auth and the handlers and is written to the server log and,
// for chat requests, to the request log once the request is done. Only the handler's
// goroutine touches it.
type requestInfo struct {
	provider string
	model    string

	client     string // set by auth: the password's name, or "llmhub"
	token      string // the gateway password's name; empty for the service password
	chat       bool   // a /v1/chat/completions request, goes to the request log
	stream     bool
	errCode    string
	usage      *llm.Usage
	estimated  bool          // usage is our estimate: the stream was interrupted (ADR 18)
	firstToken time.Duration // streams: time to the first chunk from the provider
}

type requestInfoKey struct{}

func infoFrom(ctx context.Context) *requestInfo {
	if ri, ok := ctx.Value(requestInfoKey{}).(*requestInfo); ok {
		return ri
	}
	return &requestInfo{}
}

// logRequests writes one line per request. It never logs bodies, headers or keys.
func (s *Server) logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ri := &requestInfo{}
		rec := &statusRecorder{ResponseWriter: w}
		next.ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), requestInfoKey{}, ri)))

		status := rec.status
		if !rec.wroteHeader {
			status = http.StatusOK
			if r.Context().Err() != nil {
				status = 499 // client closed the request before any answer, as in nginx
			}
		}

		if ri.chat {
			s.log.Add(logEntry(start, status, ri))
		}
		attrs := []any{
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
		}
		// Only model requests have them; empty fields on every /api line are noise.
		if ri.provider != "" {
			attrs = append(attrs, "provider", ri.provider, "model", ri.model)
		}
		s.Logger.Info("request", attrs...)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (r *statusRecorder) WriteHeader(status int) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = status, true
	}
	r.ResponseWriter.WriteHeader(status)
}

func (r *statusRecorder) Write(p []byte) (int, error) {
	if !r.wroteHeader {
		r.status, r.wroteHeader = http.StatusOK, true
	}
	return r.ResponseWriter.Write(p)
}

// Flush is needed for streaming: sse.Writer requires an http.Flusher.
func (r *statusRecorder) Flush() {
	if f, ok := r.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}

func (r *statusRecorder) Unwrap() http.ResponseWriter { return r.ResponseWriter }
