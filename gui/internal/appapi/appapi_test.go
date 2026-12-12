package appapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// fakeLauncher stands in for llmhub serve as a process of the OS.
type fakeLauncher struct {
	running  bool
	port     int
	found    bool
	startErr error
	starts   int
	stops    int
}

func (f *fakeLauncher) Start(context.Context) error {
	f.starts++
	if f.startErr != nil {
		return f.startErr
	}
	f.running, f.port = true, 4000
	return nil
}

func (f *fakeLauncher) Stop() error {
	f.stops++
	f.running, f.port = false, 0
	return nil
}

func (f *fakeLauncher) Running() bool { return f.running }
func (f *fakeLauncher) Port() int     { return f.port }
func (f *fakeLauncher) Found() bool   { return f.found }

func memory() uint64 { return 24 << 30 }

func TestAppInfo(t *testing.T) {
	tests := []struct {
		name     string
		mode     string
		launcher *fakeLauncher
		want     string
	}{
		{
			name:     "desktop, serve running",
			mode:     ModeDesktop,
			launcher: &fakeLauncher{running: true, port: 4000, found: true},
			want:     `{"mode":"desktop","memory_bytes":25769803776,"gateway":{"running":true,"port":4000},"llmhub_found":true}`,
		},
		{
			name:     "web, serve stopped",
			mode:     ModeWeb,
			launcher: &fakeLauncher{found: true},
			want:     `{"mode":"web","memory_bytes":25769803776,"gateway":{"running":false,"port":null},"llmhub_found":true}`,
		},
		{
			name:     "llmhub not installed",
			mode:     ModeDesktop,
			launcher: &fakeLauncher{},
			want:     `{"mode":"desktop","memory_bytes":25769803776,"gateway":{"running":false,"port":null},"llmhub_found":false}`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler(Deps{Mode: tt.mode, Launcher: tt.launcher, MemoryBytes: memory})

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/app/info", nil))

			if rec.Code != http.StatusOK {
				t.Fatalf("status %d", rec.Code)
			}
			if got := strings.TrimSpace(rec.Body.String()); got != tt.want {
				t.Fatalf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func TestAppInfoWebModeForbidsGateway(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		path       string
		wantStatus int
		wantCode   string
		wantStarts int
		wantStops  int
	}{
		{name: "web start", mode: ModeWeb, path: "/app/gateway/start", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "web stop", mode: ModeWeb, path: "/app/gateway/stop", wantStatus: http.StatusForbidden, wantCode: "forbidden"},
		{name: "desktop start", mode: ModeDesktop, path: "/app/gateway/start", wantStatus: http.StatusNoContent, wantStarts: 1},
		{name: "desktop stop", mode: ModeDesktop, path: "/app/gateway/stop", wantStatus: http.StatusNoContent, wantStops: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &fakeLauncher{found: true}
			h := Handler(Deps{Mode: tt.mode, Launcher: l, MemoryBytes: memory})

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, tt.path, strings.NewReader("{}")))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantCode != "" {
				if got := errorCode(t, rec); got != tt.wantCode {
					t.Fatalf("code %q, want %q", got, tt.wantCode)
				}
			}
			if l.starts != tt.wantStarts || l.stops != tt.wantStops {
				t.Fatalf("starts %d, stops %d; want %d, %d", l.starts, l.stops, tt.wantStarts, tt.wantStops)
			}
		})
	}
}

func TestGatewayStartErrors(t *testing.T) {
	tests := []struct {
		name       string
		launcher   *fakeLauncher
		wantStatus int
		wantCode   string
	}{
		{name: "llmhub not installed", launcher: &fakeLauncher{}, wantStatus: http.StatusConflict, wantCode: "llmhub_not_found"},
		{name: "serve did not start", launcher: &fakeLauncher{found: true, startErr: errors.New("llmhub serve exited: exit status 1")}, wantStatus: http.StatusBadGateway, wantCode: "gateway_start_failed"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := Handler(Deps{Mode: ModeDesktop, Launcher: tt.launcher, MemoryBytes: memory})

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/app/gateway/start", strings.NewReader("{}")))

			if rec.Code != tt.wantStatus || errorCode(t, rec) != tt.wantCode {
				t.Fatalf("got %d %s, want %d %s", rec.Code, rec.Body.String(), tt.wantStatus, tt.wantCode)
			}
		})
	}
}

func TestUnknownAppPath(t *testing.T) {
	tests := []struct{ method, path string }{
		{http.MethodGet, "/app/nope"},
		{http.MethodGet, "/app/gateway/start"},
		{http.MethodPost, "/app/info"},
	}
	for _, tt := range tests {
		t.Run(tt.method+" "+tt.path, func(t *testing.T) {
			h := Handler(Deps{Mode: ModeDesktop, Launcher: &fakeLauncher{found: true}, MemoryBytes: memory})
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(tt.method, tt.path, nil))
			if rec.Code != http.StatusNotFound || errorCode(t, rec) != "unknown_url" {
				t.Fatalf("got %d %s", rec.Code, rec.Body.String())
			}
		})
	}
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Error struct{ Code string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("body %q: %v", rec.Body.String(), err)
	}
	return body.Error.Code
}
