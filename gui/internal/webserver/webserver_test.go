package webserver

import (
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"
)

var assets = fstest.MapFS{
	"index.html":    {Data: []byte("<!doctype html>app")},
	"assets/app.js": {Data: []byte("console.log(1)")},
}

const host = "127.0.0.1:4001"

// fakeCore counts the requests that got past the web server's guards.
type fakeCore struct{ hits atomic.Int32 }

func (c *fakeCore) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	c.hits.Add(1)
	io.WriteString(w, "api "+r.URL.Path)
}

func newServer(core http.Handler) *Server { return New(assets, core, 4001) }

// keyOf is the one-time key of a link the app opens.
func keyOf(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Host != host {
		t.Fatalf("link %q", link)
	}
	return u.Query().Get("k")
}

// open follows a link like a browser: it returns the status and the session cookie, if any.
func open(t *testing.T, srv *Server, target string) (int, *http.Cookie) {
	t.Helper()
	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, request{target: target}.build(""))
	for _, c := range rec.Result().Cookies() {
		if c.Name == SessionCookie {
			return rec.Code, c
		}
	}
	return rec.Code, nil
}

// login opens a fresh link and returns the session it gives.
func login(t *testing.T, srv *Server) string {
	t.Helper()
	code, c := open(t, srv, "/?k="+keyOf(t, srv.NewLink()))
	if code != http.StatusSeeOther || c == nil {
		t.Fatalf("login: %d, cookie %v", code, c)
	}
	return c.Value
}

type request struct {
	method, target, host string
	header               map[string]string
	cookie               bool // the session cookie of a browser opened with the right key
}

func (r request) build(session string) *http.Request {
	method := r.method
	if method == "" {
		method = http.MethodGet
	}
	req := httptest.NewRequest(method, r.target, strings.NewReader("{}"))
	req.Host = host
	if r.host != "" {
		req.Host = r.host
	}
	for k, v := range r.header {
		req.Header.Set(k, v)
	}
	if r.cookie {
		req.AddCookie(&http.Cookie{Name: SessionCookie, Value: session})
	}
	return req
}

var gui = map[string]string{GUIHeader: "1"}

func with(h map[string]string, kv ...string) map[string]string {
	out := map[string]string{}
	for k, v := range h {
		out[k] = v
	}
	for i := 0; i < len(kv); i += 2 {
		out[kv[i]] = kv[i+1]
	}
	return out
}

func TestHandler(t *testing.T) {
	tests := []struct {
		name       string
		req        request
		wantStatus int
		wantBody   string // "" — not checked
		wantCode   string // error code in the body
		wantCore   bool   // the request reached the core
	}{
		{name: "index", req: request{target: "/"}, wantStatus: 200, wantBody: "<!doctype html>app"},
		{name: "client route reloaded", req: request{target: "/providers"}, wantStatus: 200, wantBody: "<!doctype html>app"},
		{name: "asset", req: request{target: "/assets/app.js"}, wantStatus: 200, wantBody: "console.log(1)"},
		{name: "missing asset", req: request{target: "/assets/missing.js"}, wantStatus: 404},
		{name: "api with session", req: request{target: "/api/providers", cookie: true, header: gui}, wantStatus: 200, wantBody: "api /api/providers", wantCore: true},
		{name: "app with session", req: request{target: "/app/info", cookie: true, header: gui}, wantStatus: 200, wantBody: "api /app/info", wantCore: true},
		{name: "localhost host", req: request{target: "/api/x", host: "localhost:4001", cookie: true, header: gui}, wantStatus: 200, wantCore: true},
		{name: "same-origin POST", req: request{method: "POST", target: "/api/skills", cookie: true, header: with(gui, "Origin", "http://127.0.0.1:4001")}, wantStatus: 200, wantCore: true},
		{name: "POST marked same-origin by the browser", req: request{method: "POST", target: "/api/skills", cookie: true, header: with(gui, "Sec-Fetch-Site", "same-origin")}, wantStatus: 200, wantCore: true},

		{name: "foreign Host (DNS rebinding)", req: request{target: "/api/providers", host: "evil.example:4001", cookie: true, header: gui}, wantStatus: 403, wantCode: "forbidden"},
		{name: "foreign Host for a page", req: request{target: "/", host: "evil.example:4001"}, wantStatus: 403, wantCode: "forbidden"},
		{name: "other port in Host", req: request{target: "/api/x", host: "127.0.0.1:9999", cookie: true, header: gui}, wantStatus: 403, wantCode: "forbidden"},
		{name: "no session cookie", req: request{target: "/api/providers", header: gui}, wantStatus: 401, wantCode: "web_session_required"},
		{name: "no session cookie for app", req: request{method: "POST", target: "/app/gateway/stop", header: gui}, wantStatus: 401, wantCode: "web_session_required"},
		{name: "cross-origin POST", req: request{method: "POST", target: "/api/skills", cookie: true, header: with(gui, "Origin", "http://evil.example")}, wantStatus: 403, wantCode: "forbidden"},
		{name: "POST without Origin", req: request{method: "POST", target: "/api/skills", cookie: true, header: gui}, wantStatus: 403, wantCode: "forbidden"},
		{name: "text/plain POST without the GUI header", req: request{method: "POST", target: "/api/skills", cookie: true, header: map[string]string{"Origin": "http://127.0.0.1:4001", "Content-Type": "text/plain"}}, wantStatus: 403, wantCode: "forbidden"},
		{name: "GET without the GUI header", req: request{target: "/api/providers", cookie: true}, wantStatus: 403, wantCode: "forbidden"},
		{name: "wrong key", req: request{target: "/?k=nope"}, wantStatus: 403, wantCode: "forbidden"},
		{name: "v1 is not served", req: request{target: "/v1/models", cookie: true, header: gui}, wantStatus: 404},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := &fakeCore{}
			srv := newServer(core)
			session := login(t, srv)
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, tt.req.build(session))

			if rec.Code != tt.wantStatus {
				t.Fatalf("status %d, want %d (%s)", rec.Code, tt.wantStatus, rec.Body.String())
			}
			if tt.wantBody != "" && rec.Body.String() != tt.wantBody {
				t.Fatalf("body %q, want %q", rec.Body.String(), tt.wantBody)
			}
			if tt.wantCode != "" && !strings.Contains(rec.Body.String(), `"code":"`+tt.wantCode+`"`) {
				t.Fatalf("body %s, want code %s", rec.Body.String(), tt.wantCode)
			}
			if got := core.hits.Load() > 0; got != tt.wantCore {
				t.Fatalf("reached the core: %v, want %v", got, tt.wantCore)
			}
			if tt.wantStatus != 200 && len(rec.Result().Cookies()) > 0 {
				t.Fatal("a refused request got a cookie")
			}
		})
	}
}

func TestRightKeySetsCookieAndRedirects(t *testing.T) {
	srv := newServer(&fakeCore{})
	key := keyOf(t, srv.NewLink())

	rec := httptest.NewRecorder()
	srv.ServeHTTP(rec, request{target: "/chat/new?k=" + key}.build(""))

	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/chat/new" {
		t.Fatalf("got %d to %q, want a redirect to /chat/new", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("cookies %v", cookies)
	}
	c := cookies[0]
	if c.Name != SessionCookie || !c.HttpOnly || c.SameSite != http.SameSiteStrictMode || c.Path != "/" {
		t.Fatalf("cookie %+v", c)
	}
	if c.Value == key || len(c.Value) < 43 {
		t.Fatalf("session %q must be a new random token, not the key %q", c.Value, key)
	}

	core := &fakeCore{}
	srv = New(assets, core, 4001)
	session := login(t, srv)
	rec = httptest.NewRecorder()
	srv.ServeHTTP(rec, request{target: "/api/providers", header: gui, cookie: true}.build(session))
	if rec.Code != 200 || core.hits.Load() != 1 {
		t.Fatalf("with the session: %d, core hits %d", rec.Code, core.hits.Load())
	}
}

func TestKeysAreOneTime(t *testing.T) {
	tests := []struct {
		name string
		key  func(t *testing.T, srv *Server) string // the key opened last
	}{
		{name: "the same link opened twice", key: func(t *testing.T, srv *Server) string {
			key := keyOf(t, srv.NewLink())
			if code, _ := open(t, srv, "/?k="+key); code != http.StatusSeeOther {
				t.Fatalf("first open: %d", code)
			}
			return key
		}},
		{name: "an old link after a new one was made", key: func(t *testing.T, srv *Server) string {
			old := keyOf(t, srv.NewLink())
			srv.NewLink()
			return old
		}},
		{name: "a session token used as a key", key: func(t *testing.T, srv *Server) string {
			return login(t, srv)
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := newServer(&fakeCore{})
			key := tt.key(t, srv)

			code, c := open(t, srv, "/?k="+key)

			if code != http.StatusForbidden || c != nil {
				t.Fatalf("got %d, cookie %v; want 403 and no session", code, c)
			}
		})
	}
}

func TestNewLinkWorksAfterAnOldSession(t *testing.T) {
	srv := newServer(&fakeCore{})
	first := login(t, srv)
	second := login(t, srv)
	if first == second {
		t.Fatal("two logins share a session")
	}
	for _, session := range []string{first, second} {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, request{target: "/app/info", header: gui, cookie: true}.build(session))
		if rec.Code != 200 {
			t.Fatalf("session %q: %d", session, rec.Code)
		}
	}
}

func TestRequireGUIHeader(t *testing.T) {
	tests := []struct {
		name   string
		header string
		want   int
	}{
		{"with header", "1", 200},
		{"without header", "", 403},
		{"other value", "yes", 403},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			core := &fakeCore{}
			req := httptest.NewRequest(http.MethodPost, "/api/x", strings.NewReader("{}"))
			if tt.header != "" {
				req.Header.Set(GUIHeader, tt.header)
			}
			rec := httptest.NewRecorder()
			RequireGUIHeader(core).ServeHTTP(rec, req)
			if rec.Code != tt.want || (core.hits.Load() == 1) != (tt.want == 200) {
				t.Fatalf("status %d, core hits %d", rec.Code, core.hits.Load())
			}
		})
	}
}

func TestIsAPI(t *testing.T) {
	tests := []struct {
		path string
		want bool
	}{
		{"/api/status", true},
		{"/app/info", true},
		{"/api", true},
		{"/v1/chat/completions", false},
		{"/apis", false},
		{"/", false},
		{"/assets/index.js", false},
	}
	for _, tt := range tests {
		if got := IsAPI(tt.path); got != tt.want {
			t.Errorf("IsAPI(%q) = %v, want %v", tt.path, got, tt.want)
		}
	}
}

func TestServeUntilCancelled(t *testing.T) {
	ln, err := Listen("127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	srv := New(assets, &fakeCore{}, port)
	go func() { done <- Serve(ctx, ln, srv) }()

	resp, err := http.Get("http://" + ln.Addr().String() + "/")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if string(body) != "<!doctype html>app" {
		t.Fatalf("body %q", body)
	}
	if link := srv.NewLink(); !strings.HasPrefix(link, "http://127.0.0.1:"+strconv.Itoa(port)+"/?k=") {
		t.Fatalf("NewLink() = %q", link)
	}

	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Serve: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Serve did not return after cancel")
	}
}

func TestListenRefusesNonLoopback(t *testing.T) {
	if _, err := Listen("0.0.0.0:0"); err == nil {
		t.Fatal("Listen accepted a non-loopback address")
	}
}

// The page renders models' answers and MCP texts: a policy without inline scripts and with
// requests only to its own origin keeps an injected script from running or sending data out.
func TestPagesCarryCSP(t *testing.T) {
	want := "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data:; connect-src 'self'"
	plain := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { io.WriteString(w, "page") })
	tests := []struct {
		name string
		h    http.Handler
		path string
	}{
		{name: "web mode, index", h: newServer(&fakeCore{}), path: "/"},
		{name: "web mode, client route", h: newServer(&fakeCore{}), path: "/providers"},
		{name: "web mode, asset", h: newServer(&fakeCore{}), path: "/assets/app.js"},
		{name: "window's asset handler", h: WithCSP(plain), path: "/"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			tt.h.ServeHTTP(rec, request{target: tt.path}.build(""))

			if got := rec.Header().Get("Content-Security-Policy"); got != want {
				t.Fatalf("Content-Security-Policy = %q, want %q", got, want)
			}
		})
	}
}

// Every menu click makes a new session; the oldest ones stop working instead of piling up for
// the app's whole life.
func TestOnlyRecentSessionsAreKept(t *testing.T) {
	core := &fakeCore{}
	srv := newServer(core)
	first := login(t, srv)
	var last string
	for range MaxSessions {
		last = login(t, srv)
	}
	call := func(session string) int {
		rec := httptest.NewRecorder()
		srv.ServeHTTP(rec, request{target: "/api/providers", cookie: true, header: gui}.build(session))
		return rec.Code
	}

	if code := call(first); code != http.StatusUnauthorized {
		t.Fatalf("the oldest session: %d, want 401", code)
	}
	if code := call(last); code != http.StatusOK {
		t.Fatalf("the newest session: %d, want 200", code)
	}
}
