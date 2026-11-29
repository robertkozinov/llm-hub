// Package server is the gateway's HTTP API in the OpenAI format (ADR 2).
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/robertkozinov/llm-hub/core/internal/config"
	"github.com/robertkozinov/llm-hub/core/internal/llm"
	"github.com/robertkozinov/llm-hub/core/internal/provider"
	"github.com/robertkozinov/llm-hub/core/internal/router"
	"github.com/robertkozinov/llm-hub/core/internal/secrets"
)

type Deps struct {
	GatewayToken string
	Router       *router.Router
	Secrets      secrets.Store // provider key by provider code; ErrNotFound means no key
	Adapter      provider.Adapter
	Logger       *slog.Logger
}

type server struct {
	Deps
}

func New(d Deps) http.Handler {
	if d.Logger == nil {
		d.Logger = slog.New(slog.DiscardHandler)
	}
	s := &server{Deps: d}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /v1/chat/completions", s.chat)
	mux.HandleFunc("/v1/chat/completions", methodNotAllowed(http.MethodPost))
	mux.HandleFunc("GET /v1/models", s.models)
	mux.HandleFunc("/v1/models", methodNotAllowed(http.MethodGet))
	mux.HandleFunc("/", notFound)

	return s.logRequests(s.auth(mux))
}

// conn builds the connection to a provider, with its key if it has one.
func (s *server) conn(p config.Provider) (provider.Conn, error) {
	key, err := s.Secrets.Get(p.Code)
	if err != nil && !errors.Is(err, secrets.ErrNotFound) {
		return provider.Conn{}, fmt.Errorf("read key for %s: %w", p.Code, err)
	}
	return provider.Conn{Code: p.Code, BaseURL: p.BaseURL, APIKey: key}, nil
}

// logProviderError leaves out the provider's own message: it may quote the API key
// ("Incorrect API key provided: sk-...") or the user's text. The client still gets it.
func (s *server) logProviderError(msg, code string, err error) {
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

// requestInfo is filled by handlers and written to the log once the request is done.
type requestInfo struct {
	provider string
	model    string
}

type requestInfoKey struct{}

func infoFrom(ctx context.Context) *requestInfo {
	if ri, ok := ctx.Value(requestInfoKey{}).(*requestInfo); ok {
		return ri
	}
	return &requestInfo{}
}

// logRequests writes one line per request. It never logs bodies, headers or keys.
func (s *server) logRequests(next http.Handler) http.Handler {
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

		s.Logger.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", status,
			"duration_ms", time.Since(start).Milliseconds(),
			"provider", ri.provider,
			"model", ri.model,
		)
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
