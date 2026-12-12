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

// fakeBrowser stands in for the system browser of the OS.
type fakeBrowser struct {
	opened []string
	err    error
}

func (f *fakeBrowser) OpenURL(u string) error {
	if f.err != nil {
		return f.err
	}
	f.opened = append(f.opened, u)
	return nil
}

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
		{http.MethodGet, "/app/open-url"},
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

func TestOpenURL(t *testing.T) {
	tests := []struct {
		name       string
		mode       string
		body       string
		wantStatus int
		wantCode   string
		wantOpened []string
	}{
		{name: "https in the window", mode: ModeDesktop, body: `{"url":"https://example.com/a?b=c"}`, wantStatus: http.StatusNoContent, wantOpened: []string{"https://example.com/a?b=c"}},
		{name: "http in the browser tab", mode: ModeWeb, body: `{"url":"http://127.0.0.1:8080/"}`, wantStatus: http.StatusNoContent, wantOpened: []string{"http://127.0.0.1:8080/"}},
		{name: "scheme in capitals", mode: ModeDesktop, body: `{"url":"HTTPS://example.com"}`, wantStatus: http.StatusNoContent, wantOpened: []string{"HTTPS://example.com"}},
		{name: "javascript", mode: ModeDesktop, body: `{"url":"javascript:alert(1)"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "file", mode: ModeDesktop, body: `{"url":"file:///etc/passwd"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "app scheme", mode: ModeWeb, body: `{"url":"x-apple.systempreferences:"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "no host", mode: ModeDesktop, body: `{"url":"https:///path"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "relative", mode: ModeDesktop, body: `{"url":"/api/status"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "empty", mode: ModeDesktop, body: `{"url":""}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "not JSON", mode: ModeDesktop, body: `https://example.com`, wantStatus: http.StatusBadRequest, wantCode: "invalid_json"},
		{name: "credentials in the address", mode: ModeDesktop, body: `{"url":"https://user:pass@example.com"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_parameter"},
		{name: "garbage after JSON", mode: ModeDesktop, body: `{"url":"https://example.com"} x`, wantStatus: http.StatusBadRequest, wantCode: "invalid_json"},
		{name: "two JSON values", mode: ModeDesktop, body: `{"url":"https://example.com"}{"url":"https://example.org"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_json"},
		{name: "body over 64 KB", mode: ModeDesktop, body: `{"url":"https://example.com/` + strings.Repeat("a", 64<<10) + `"}`, wantStatus: http.StatusRequestEntityTooLarge, wantCode: "request_too_large"},
		{name: "unknown field", mode: ModeDesktop, body: `{"url":"https://example.com","target":"_self"}`, wantStatus: http.StatusBadRequest, wantCode: "invalid_json"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			b := &fakeBrowser{}
			h := Handler(Deps{Mode: tt.mode, Launcher: &fakeLauncher{found: true}, MemoryBytes: memory, Browser: b})

			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/app/open-url", strings.NewReader(tt.body)))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantCode != "" {
				if got := errorCode(t, rec); got != tt.wantCode {
					t.Fatalf("code %q, want %q", got, tt.wantCode)
				}
			}
			if strings.Join(b.opened, " ") != strings.Join(tt.wantOpened, " ") {
				t.Fatalf("opened %q, want %q", b.opened, tt.wantOpened)
			}
		})
	}
}

func TestOpenURLInvalidNamesParam(t *testing.T) {
	h := Handler(Deps{Mode: ModeDesktop, Launcher: &fakeLauncher{found: true}, MemoryBytes: memory, Browser: &fakeBrowser{}})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/app/open-url", strings.NewReader(`{"url":"ftp://example.com"}`)))

	var body struct {
		Error struct{ Code, Param string }
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error.Param != "url" {
		t.Fatalf("got %d %s, want param url", rec.Code, rec.Body.String())
	}
}

func TestOpenURLBrowserFails(t *testing.T) {
	h := Handler(Deps{Mode: ModeDesktop, Launcher: &fakeLauncher{found: true}, MemoryBytes: memory, Browser: &fakeBrowser{err: errors.New("no browser")}})

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/app/open-url", strings.NewReader(`{"url":"https://example.com"}`)))

	if rec.Code != http.StatusBadGateway || errorCode(t, rec) != "open_url_failed" {
		t.Fatalf("got %d %s", rec.Code, rec.Body.String())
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
