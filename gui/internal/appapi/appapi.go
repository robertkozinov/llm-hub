// Package appapi is what only the app knows, served under /app/*: desktop or web mode,
// the Mac's memory, starting or stopping llmhub serve (the gateway switch) and opening
// a link in the system browser.
package appapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/robertkozinov/llm-hub/gui/internal/apierr"
)

const (
	ModeDesktop = "desktop"
	ModeWeb     = "web"
)

// The same limit as the core's /api bodies (api.md, section 1).
const maxBody = 64 << 10

// The longest the gateway switch waits for serve; the launcher has its own, shorter, limits.
const gatewayTimeout = 30 * time.Second

// Launcher is llmhub serve as a process; coreconn.Launcher in the app, a fake in tests.
type Launcher interface {
	Start(ctx context.Context) error
	Stop() error
	Running() bool
	Port() int // 0 when serve is not running
	Found() bool
}

// Browser is the system browser; the app's own in the app, a fake in tests.
type Browser interface {
	OpenURL(url string) error
}

type Deps struct {
	Mode        string // ModeDesktop or ModeWeb
	Launcher    Launcher
	MemoryBytes func() uint64
	Browser     Browser
}

type info struct {
	Mode        string  `json:"mode"`
	MemoryBytes uint64  `json:"memory_bytes"`
	Gateway     gateway `json:"gateway"`
	LLMHubFound bool    `json:"llmhub_found"`
}

type gateway struct {
	Running bool `json:"running"`
	Port    *int `json:"port"`
}

func Handler(deps Deps) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /app/info", func(w http.ResponseWriter, r *http.Request) {
		gw := gateway{Running: deps.Launcher.Running()}
		if port := deps.Launcher.Port(); port != 0 {
			gw.Port = &port
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(info{
			Mode:        deps.Mode,
			MemoryBytes: deps.MemoryBytes(),
			Gateway:     gw,
			LLMHubFound: deps.Launcher.Found(),
		})
	})
	mux.Handle("POST /app/gateway/start", desktopOnly(deps.Mode, func(w http.ResponseWriter, r *http.Request) {
		if !deps.Launcher.Found() {
			apierr.Write(w, http.StatusConflict, "llmhub_not_found", "llmhub is not found next to the app or in PATH")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), gatewayTimeout)
		defer cancel()
		if err := deps.Launcher.Start(ctx); err != nil {
			apierr.Write(w, http.StatusBadGateway, "gateway_start_failed", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.Handle("POST /app/gateway/stop", desktopOnly(deps.Mode, func(w http.ResponseWriter, r *http.Request) {
		if err := deps.Launcher.Stop(); err != nil {
			apierr.Write(w, http.StatusBadGateway, "gateway_stop_failed", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /app/open-url", func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			URL string `json:"url"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxBody))
		dec.DisallowUnknownFields()
		err := dec.Decode(&body)
		if err == nil && dec.More() {
			err = errors.New("more than one JSON value")
		}
		if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
			apierr.Write(w, http.StatusRequestEntityTooLarge, "request_too_large", "the body is over 64 KB")
			return
		}
		if err != nil {
			apierr.Write(w, http.StatusBadRequest, "invalid_json", "the body is not {\"url\": \"...\"}")
			return
		}
		if !webURL(body.URL) {
			writeParamError(w, "invalid_parameter", "url must be an absolute http or https address", "url")
			return
		}
		if err := deps.Browser.OpenURL(body.URL); err != nil {
			apierr.Write(w, http.StatusBadGateway, "open_url_failed", err.Error())
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("/app/", func(w http.ResponseWriter, r *http.Request) {
		apierr.Write(w, http.StatusNotFound, "unknown_url", "unknown path or method: "+r.Method+" "+r.URL.Path)
	})
	return mux
}

// webURL: only pages go to the system browser. Other schemes would let a link in a model's
// answer or an MCP tool's text start local programs (file:, custom app schemes).
func webURL(raw string) bool {
	u, err := url.Parse(raw)
	// user:password@ in a link makes it look like one site while it opens another.
	if err != nil || u.Host == "" || u.User != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

// writeParamError is apierr.Write with the param of api.md, section 1.
func writeParamError(w http.ResponseWriter, code, message, param string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusBadRequest)
	json.NewEncoder(w).Encode(map[string]any{"error": map[string]string{
		"message": message, "type": "invalid_request_error", "code": code, "param": param,
	}})
}

// desktopOnly: a browser tab must not be able to stop the gateway it is served through,
// and any page on the machine can reach 127.0.0.1:4001.
func desktopOnly(mode string, next http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if mode != ModeDesktop {
			apierr.Write(w, http.StatusForbidden, "forbidden", "the gateway is switched only from the desktop app")
			return
		}
		next(w, r)
	})
}
