// Package appapi is what only the app knows, served under /app/*: desktop or web mode,
// the Mac's memory, and starting or stopping llmhub serve (the gateway switch).
package appapi

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/robertkozinov/llm-hub/gui/internal/apierr"
)

const (
	ModeDesktop = "desktop"
	ModeWeb     = "web"
)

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

type Deps struct {
	Mode        string // ModeDesktop or ModeWeb
	Launcher    Launcher
	MemoryBytes func() uint64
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
	mux.HandleFunc("/app/", func(w http.ResponseWriter, r *http.Request) {
		apierr.Write(w, http.StatusNotFound, "unknown_url", "unknown path or method: "+r.Method+" "+r.URL.Path)
	})
	return mux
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
